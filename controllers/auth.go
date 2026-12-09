package controllers

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"GESTOCK_MID/models"

	"github.com/beego/beego/v2/client/orm"
	beego "github.com/beego/beego/v2/server/web"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

type AuthController struct {
	beego.Controller
}

const vencimientoAcceso = "interval '15 minutes'"
const vencimientoSesion = "interval '8 hours'"

func (c *AuthController) responder(status int, data any) {
	c.Ctx.Output.Header("Cache-Control", "no-store")
	c.Ctx.Output.SetStatus(status)
	c.Data["json"] = data
	_ = c.ServeJSON()
}

func (c *AuthController) fallo(status int, mensaje string) {
	c.responder(status, map[string]any{"status": status, "mensaje": mensaje})
}

func (c *AuthController) falloBD(err error) {
	log.Printf("Auth: error de almacenamiento (%T)", err)
	c.fallo(http.StatusInternalServerError, "No se pudo completar la operación de autenticación.")
}

func hashToken(token string) string {
	suma := sha256.Sum256([]byte(token))
	return hex.EncodeToString(suma[:])
}

func tokenNuevo() (string, error) {
	var datos [32]byte
	_, err := rand.Read(datos[:])
	return hex.EncodeToString(datos[:]), err
}

func (c *AuthController) Login() {
	var datos struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil ||
		len(datos.Email) > 254 || len(datos.Password) > 72 || datos.Email == "" || datos.Password == "" {
		c.fallo(http.StatusBadRequest, "Indica un correo y una contraseña válidos.")
		return
	}
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	ctx := c.Ctx.Request.Context()
	var cuenta models.Cuenta
	var hash string
	var permisos pq.StringArray
	err = db.QueryRowContext(ctx, `
		SELECT u.id, u.nombre, u.correo, r.nombre, r.id, u.activo, u.contrasena_hash, u.permisos_modulos
		FROM seguridad.usuario u JOIN seguridad.rol r ON r.id = u.id_rol
		WHERE u.correo = $1 AND u.activo`, strings.ToLower(strings.TrimSpace(datos.Email))).
		Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.Rol, &cuenta.RolID, &cuenta.Activo, &hash, &permisos)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		c.falloBD(err)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		// Igualar el coste de verificar una cuenta inexistente.
		hash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(datos.Password)) != nil || err != nil {
		c.fallo(http.StatusUnauthorized, "Credenciales incorrectas.")
		return
	}
	acceso, err := tokenNuevo()
	if err != nil {
		c.falloBD(err)
		return
	}
	refresh, err := tokenNuevo()
	if err != nil {
		c.falloBD(err)
		return
	}
	agente := []rune(c.Ctx.Request.UserAgent())
	if len(agente) > 512 {
		agente = agente[:512]
	}
	resultado, err := db.ExecContext(ctx, `
		INSERT INTO seguridad.sesion
		    (id_usuario, token_hash, refresh_hash, navegador, acceso_expira_en, expira_en)
		SELECT id, $2, $3, $4, now() + `+vencimientoAcceso+`, now() + `+vencimientoSesion+`
		FROM seguridad.usuario WHERE id = $1 AND contrasena_hash = $5 AND activo FOR UPDATE`,
		cuenta.ID, hashToken(acceso), hashToken(refresh), string(agente), hash)
	if err != nil {
		c.falloBD(err)
		return
	}
	cantidad, err := resultado.RowsAffected()
	if err != nil {
		c.falloBD(err)
		return
	}
	if cantidad != 1 {
		c.fallo(http.StatusUnauthorized, "Credenciales incorrectas.")
		return
	}
	cuenta.Permisos = permisosEfectivos(cuenta.Rol, permisos)
	cuenta.PermisosPersonalizados = cuenta.Rol != "Administrador" && permisos != nil
	c.responder(http.StatusOK, map[string]any{"accessToken": acceso, "refreshToken": refresh, "usuario": cuenta})
}

func (c *AuthController) Refresh() {
	refresh := c.Ctx.Request.Header.Get("X-Refresh-Token")
	if len(refresh) != 64 {
		c.fallo(http.StatusUnauthorized, "La sesión expiró.")
		return
	}
	acceso, err := tokenNuevo()
	if err != nil {
		c.falloBD(err)
		return
	}
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	var id int64
	err = db.QueryRowContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.sesion s
		SET token_hash = $1, acceso_expira_en = now() + `+vencimientoAcceso+`, ultima_actividad = now()
		FROM seguridad.usuario u
		WHERE s.refresh_hash = $2 AND s.revocada_en IS NULL AND s.expira_en > now()
		  AND u.id = s.id_usuario AND u.activo
		RETURNING s.id`, hashToken(acceso), hashToken(refresh)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(http.StatusUnauthorized, "La sesión expiró.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]string{"accessToken": acceso})
}

func (c *AuthController) autenticar() (*sql.DB, int64, int, string, bool) {
	var sesionID int64
	var usuarioID int
	var rol string
	esquema, token, _ := strings.Cut(c.Ctx.Request.Header.Get("Authorization"), " ")
	if !strings.EqualFold(esquema, "Bearer") || len(token) != 64 {
		c.fallo(http.StatusUnauthorized, "Inicia sesión para continuar.")
		return nil, 0, 0, "", false
	}
	db, err := orm.GetDB()
	if err == nil {
		err = db.QueryRowContext(c.Ctx.Request.Context(), `
			UPDATE seguridad.sesion s SET ultima_actividad = now()
			FROM seguridad.usuario u JOIN seguridad.rol r ON r.id = u.id_rol
			WHERE s.token_hash = $1 AND s.revocada_en IS NULL
			  AND s.expira_en > now() AND s.acceso_expira_en > now()
			  AND u.id = s.id_usuario AND u.activo
			RETURNING s.id, u.id, r.nombre`, hashToken(token)).Scan(&sesionID, &usuarioID, &rol)
	}
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(http.StatusUnauthorized, "La sesión expiró.")
		return nil, 0, 0, "", false
	}
	if err != nil {
		c.falloBD(err)
		return nil, 0, 0, "", false
	}
	return db, sesionID, usuarioID, rol, true
}

func (c *AuthController) CrearUsuario() {
	_, _, _, rol, ok := c.autenticar()
	if !ok {
		return
	}
	if rol != "Administrador" {
		c.fallo(http.StatusForbidden, "Solo un administrador puede crear usuarios.")
		return
	}
	var datos models.AltaCuenta
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil {
		c.fallo(http.StatusBadRequest, "El cuerpo debe ser JSON válido.")
		return
	}
	if !c.prepararEnvioVerificacion() {
		return
	}
	codigo, err := generarCodigo()
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	correo := strings.ToLower(strings.TrimSpace(datos.Email))
	cuenta, err := models.CrearCuentaPendiente(c.Ctx.Request.Context(), datos, hashActivacion(correo, codigo))
	if err != nil {
		<-enviosRecuperacion
	}
	var pgError *pq.Error
	switch {
	case errors.Is(err, models.ErrDatosUsuario):
		c.fallo(http.StatusBadRequest, "Verifica el nombre, correo, rol y contraseña: mínimo 8 caracteres, mayúscula, minúscula, número y símbolo (máximo 72 bytes).")
	case errors.As(err, &pgError) && pgError.Code == "23505":
		c.fallo(http.StatusConflict, "Ya existe una cuenta con ese correo.")
	case err != nil:
		c.falloBD(err)
	default:
		enviarActivacion(cuenta.Email, codigo)
		c.responder(http.StatusCreated, cuenta)
	}
}

func (c *AuthController) ListarUsuarios() {
	db, _, _, rol, ok := c.autenticar()
	if !ok {
		return
	}
	if rol != "Administrador" {
		c.fallo(http.StatusForbidden, "Solo un administrador puede listar usuarios.")
		return
	}
	rows, err := db.QueryContext(c.Ctx.Request.Context(), `
		SELECT u.id, u.nombre, u.correo, r.nombre, r.id, u.activo,
		       u.verificacion_pendiente, u.correo_verificado_en, u.permisos_modulos,
		       (SELECT count(*) FROM seguridad.sesion s WHERE s.id_usuario = u.id
		          AND s.revocada_en IS NULL AND s.expira_en > now())
		FROM seguridad.usuario u JOIN seguridad.rol r ON r.id = u.id_rol ORDER BY u.id`)
	if err != nil {
		c.falloBD(err)
		return
	}
	defer rows.Close()
	type usuarioGestion struct {
		models.Cuenta
		VerificacionPendiente bool       `json:"verificacion_pendiente"`
		CorreoVerificadoEn    *time.Time `json:"correo_verificado_en"`
		SesionesActivas       int        `json:"sesiones_activas"`
	}
	cuentas := []usuarioGestion{}
	for rows.Next() {
		var cuenta usuarioGestion
		var permisos pq.StringArray
		if err := rows.Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.Rol, &cuenta.RolID,
			&cuenta.Activo, &cuenta.VerificacionPendiente, &cuenta.CorreoVerificadoEn, &permisos, &cuenta.SesionesActivas); err != nil {
			c.falloBD(err)
			return
		}
		cuenta.Permisos = permisosEfectivos(cuenta.Rol, permisos)
		cuenta.PermisosPersonalizados = cuenta.Rol != "Administrador" && permisos != nil
		cuentas = append(cuentas, cuenta)
	}
	if err := rows.Err(); err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]any{"Success": true, "Status": 200, "Data": cuentas})
}

func (c *AuthController) Sesiones() {
	db, sesionID, usuarioID, _, ok := c.autenticar()
	if !ok {
		return
	}
	rows, err := db.QueryContext(c.Ctx.Request.Context(), `
		SELECT id, navegador, ultima_actividad, expira_en
		FROM seguridad.sesion
		WHERE id_usuario = $1 AND revocada_en IS NULL AND expira_en > now()
		ORDER BY (id = $2) DESC, ultima_actividad DESC, id DESC`, usuarioID, sesionID)
	if err != nil {
		c.falloBD(err)
		return
	}
	defer rows.Close()
	type sesion struct {
		ID        int64     `json:"id"`
		Navegador string    `json:"navegador"`
		Actividad time.Time `json:"ultima_actividad"`
		Expira    time.Time `json:"expira_en"`
		EsActual  bool      `json:"es_actual"`
	}
	lista := []sesion{}
	for rows.Next() {
		var s sesion
		if err := rows.Scan(&s.ID, &s.Navegador, &s.Actividad, &s.Expira); err != nil {
			c.falloBD(err)
			return
		}
		s.EsActual = s.ID == sesionID
		lista = append(lista, s)
	}
	if err := rows.Err(); err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]any{"Success": true, "Status": 200, "Data": lista})
}

func (c *AuthController) Logout() {
	refresh := c.Ctx.Request.Header.Get("X-Refresh-Token")
	if len(refresh) == 64 {
		db, err := orm.GetDB()
		if err == nil {
			_, err = db.ExecContext(c.Ctx.Request.Context(), `
				UPDATE seguridad.sesion SET revocada_en = now()
				WHERE refresh_hash = $1 AND revocada_en IS NULL`, hashToken(refresh))
		}
		if err != nil {
			c.falloBD(err)
			return
		}
		c.responder(http.StatusOK, map[string]bool{"Success": true})
		return
	}
	db, sesionID, _, _, ok := c.autenticar()
	if !ok {
		return
	}
	_, err := db.ExecContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.sesion SET revocada_en = now()
		WHERE id = $1 AND revocada_en IS NULL`, sesionID)
	if err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]bool{"Success": true})
}

func (c *AuthController) CerrarSesion() {
	objetivo, err := strconv.ParseInt(c.Ctx.Input.Param(":id"), 10, 64)
	if err != nil || objetivo <= 0 {
		c.fallo(http.StatusBadRequest, "Identificador de sesión inválido.")
		return
	}
	c.cerrarOtras(objetivo)
}

func (c *AuthController) CerrarOtras() {
	c.cerrarOtras(0)
}

func (c *AuthController) cerrarOtras(objetivo int64) {
	db, sesionID, usuarioID, _, ok := c.autenticar()
	if !ok {
		return
	}
	res, err := db.ExecContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.sesion SET revocada_en = now()
		WHERE id_usuario = $1 AND id <> $2 AND ($3::bigint = 0 OR id = $3)
		  AND revocada_en IS NULL AND expira_en > now()`, usuarioID, sesionID, objetivo)
	if err != nil {
		c.falloBD(err)
		return
	}
	cantidad, err := res.RowsAffected()
	if err != nil {
		c.falloBD(err)
		return
	}
	if objetivo > 0 && cantidad == 0 {
		c.fallo(http.StatusNotFound, "La sesión no está disponible.")
		return
	}
	c.responder(http.StatusOK, map[string]bool{"Success": true})
}

func (c *AuthController) usuarioEditable() (*sql.DB, int, bool) {
	db, _, administrador, rol, ok := c.autenticar()
	if !ok {
		return nil, 0, false
	}
	if rol != "Administrador" {
		c.fallo(http.StatusForbidden, "Solo un administrador puede gestionar usuarios.")
		return nil, 0, false
	}
	id, err := strconv.Atoi(c.Ctx.Input.Param(":id"))
	if err != nil || id <= 0 {
		c.fallo(http.StatusBadRequest, "Identificador de usuario inválido.")
		return nil, 0, false
	}
	if id == administrador {
		c.fallo(http.StatusForbidden, "Esta operación requiere otra cuenta administradora.")
		return nil, 0, false
	}
	return db, id, true
}

func (c *AuthController) ActualizarUsuario() {
	db, id, ok := c.usuarioEditable()
	if !ok {
		return
	}
	var datos struct {
		models.AltaCuenta
		Personalizar *bool    `json:"personalizar_permisos"`
		Permisos     []string `json:"permisos"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil || (datos.RolID <= 0 && strings.TrimSpace(datos.Rol) == "") {
		c.fallo(http.StatusBadRequest, "Indica un nombre, correo y rol válidos.")
		return
	}
	nombre, correo, valido := models.NormalizarIdentidad(datos.Nombre, datos.Email)
	if !valido {
		c.fallo(http.StatusBadRequest, "Indica un nombre y correo válidos.")
		return
	}
	var cuenta models.Cuenta
	var permisos pq.StringArray
	if datos.Personalizar != nil && *datos.Personalizar {
		if !permisosValidos(datos.Permisos) || datos.Permisos == nil {
			c.fallo(http.StatusBadRequest, "Los permisos seleccionados no son válidos.")
			return
		}
		permisos = pq.StringArray(datos.Permisos)
	}
	err := db.QueryRowContext(c.Ctx.Request.Context(), `
		WITH editado AS (
			UPDATE seguridad.usuario u SET nombre = $2, correo = $3, id_rol = r.id,
 permisos_modulos = CASE WHEN r.nombre = 'Administrador' THEN NULL WHEN $6 THEN $7::text[] WHEN r.id <> u.id_rol THEN NULL ELSE u.permisos_modulos END,
			  activo = CASE WHEN u.correo <> $3 THEN false ELSE u.activo END,
			  verificacion_pendiente = CASE WHEN u.correo <> $3 THEN (u.activo OR u.verificacion_pendiente) ELSE u.verificacion_pendiente END,
			  correo_verificado_en = CASE WHEN u.correo <> $3 THEN NULL ELSE u.correo_verificado_en END,
			  verificacion_codigo_hash = CASE WHEN u.correo <> $3 THEN NULL ELSE u.verificacion_codigo_hash END,
			  verificacion_expira_en = CASE WHEN u.correo <> $3 THEN NULL ELSE u.verificacion_expira_en END,
			  verificacion_intentos = CASE WHEN u.correo <> $3 THEN 0 ELSE u.verificacion_intentos END,
			  verificacion_solicitado_en = CASE WHEN u.correo <> $3 THEN NULL ELSE u.verificacion_solicitado_en END,
			  verificacion_ventana_inicio = CASE WHEN u.correo <> $3 THEN NULL ELSE u.verificacion_ventana_inicio END,
			  verificacion_solicitudes = CASE WHEN u.correo <> $3 THEN 0 ELSE u.verificacion_solicitudes END
			FROM seguridad.rol r WHERE u.id = $1 AND (($4 > 0 AND r.id = $4) OR ($4 <= 0 AND r.nombre = $5))
			RETURNING u.id, u.nombre, u.correo, r.nombre AS rol, r.id AS rol_id, u.activo
		), revocadas AS (
			UPDATE seguridad.sesion SET revocada_en = now()
			WHERE id_usuario IN (SELECT id FROM editado) AND revocada_en IS NULL
		), recuperaciones AS (
			DELETE FROM seguridad.recuperacion_contrasena
			WHERE id_usuario IN (SELECT id FROM editado WHERE NOT activo)
		)
		SELECT id, nombre, correo, rol, rol_id, activo FROM editado`, id, nombre, correo, datos.RolID, strings.TrimSpace(datos.Rol), datos.Personalizar != nil, permisos).
		Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.Rol, &cuenta.RolID, &cuenta.Activo)
	var pgError *pq.Error
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.fallo(http.StatusNotFound, "El usuario o el rol no existe.")
	case errors.As(err, &pgError) && pgError.Code == "23505":
		c.fallo(http.StatusConflict, "Ya existe una cuenta con ese correo.")
	case err != nil:
		c.falloBD(err)
	default:
		c.responder(http.StatusOK, map[string]any{"Success": true, "Status": 200, "Data": cuenta})
	}
}

func (c *AuthController) DesactivarUsuario() {
	db, id, ok := c.usuarioEditable()
	if !ok {
		return
	}
	var actualizado int
	err := db.QueryRowContext(c.Ctx.Request.Context(), `
		WITH desactivado AS (
			UPDATE seguridad.usuario SET activo = false, verificacion_pendiente = false, verificacion_codigo_hash = NULL WHERE id = $1 RETURNING id
		), revocadas AS (
			UPDATE seguridad.sesion SET revocada_en = now()
			WHERE id_usuario IN (SELECT id FROM desactivado) AND revocada_en IS NULL
		)
		SELECT id FROM desactivado`, id).Scan(&actualizado)
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(http.StatusNotFound, "El usuario no existe.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]bool{"Success": true})
}
