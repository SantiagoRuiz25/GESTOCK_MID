package controllers

import (
	"GESTOCK_MID/ambito"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"strings"

	"GESTOCK_MID/helpers/helpers"
	"GESTOCK_MID/models"
	"github.com/beego/beego/v2/client/orm"
)

func generarCodigo() (string, error) {
	numero, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", numero.Int64()), nil
}

func hashActivacion(correo, codigo string) string {
	return hashCodigo("activacion:"+correo, codigo)
}

func (c *AuthController) prepararEnvioVerificacion() bool {
	if !helpers.CorreoConfigurado() || len(os.Getenv("GESTOCK_RECOVERY_SECRET")) < 32 {
		c.fallo(http.StatusServiceUnavailable, "El correo de Gestock todavía no está configurado.")
		return false
	}
	select {
	case enviosRecuperacion <- struct{}{}:
		return true
	default:
		c.fallo(http.StatusServiceUnavailable, "Inténtalo nuevamente en unos minutos.")
		return false
	}
}

func enviarActivacion(correo, codigo string) {
	go func() {
		defer func() { <-enviosRecuperacion }()
		if err := helpers.EnviarCorreoActivacion(correo, codigo); err != nil {
			log.Printf("Activación: no se pudo enviar el correo: %v", err)
			return
		}
		log.Print("Activación: mensaje aceptado por SMTP.")
	}()
}

func (c *AuthController) ReenviarActivacion() {
	var datos struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil {
		c.fallo(http.StatusBadRequest, "Indica un correo válido.")
		return
	}
	_, correo, valido := models.NormalizarIdentidad("Gestock", datos.Email)
	if !valido {
		c.fallo(http.StatusBadRequest, "Indica un correo válido.")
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
	db, err := orm.GetDB()
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	var id int
	err = db.QueryRowContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.usuario SET
		  verificacion_codigo_hash = $2,
		  verificacion_expira_en = now() + interval '10 minutes',
		  verificacion_intentos = 0, verificacion_solicitado_en = now(),
		  verificacion_solicitudes = CASE WHEN verificacion_ventana_inicio IS NULL OR verificacion_ventana_inicio <= now() - interval '1 hour' THEN 1 ELSE verificacion_solicitudes + 1 END,
		  verificacion_ventana_inicio = CASE WHEN verificacion_ventana_inicio IS NULL OR verificacion_ventana_inicio <= now() - interval '1 hour' THEN now() ELSE verificacion_ventana_inicio END
		WHERE correo = $1 AND verificacion_pendiente AND NOT activo
		  AND (verificacion_solicitado_en IS NULL OR verificacion_solicitado_en <= now() - interval '1 minute')
		  AND (verificacion_ventana_inicio IS NULL OR verificacion_ventana_inicio <= now() - interval '1 hour' OR verificacion_solicitudes < 5)
		RETURNING id`, correo, hashActivacion(correo, codigo)).Scan(&id)
	if err != nil {
		<-enviosRecuperacion
		if !errors.Is(err, sql.ErrNoRows) {
			c.falloBD(err)
			return
		}
	} else {
		enviarActivacion(correo, codigo)
	}
	c.responder(http.StatusAccepted, map[string]string{"mensaje": "Si la cuenta está pendiente de verificación, recibirás un código. Espera un minuto entre solicitudes."})
}

func (c *AuthController) ConfirmarActivacion() {
	if len(os.Getenv("GESTOCK_RECOVERY_SECRET")) < 32 {
		c.fallo(http.StatusServiceUnavailable, "La verificación por correo aún no está configurada.")
		return
	}
	var datos struct {
		Email  string `json:"email"`
		Codigo string `json:"codigo"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil || !codigoValido.MatchString(datos.Codigo) {
		c.fallo(http.StatusBadRequest, "Indica un código de seis dígitos.")
		return
	}
	correo := strings.ToLower(strings.TrimSpace(datos.Email))
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	var correcto bool
	err = db.QueryRowContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.usuario SET
		  verificacion_intentos = verificacion_intentos + 1,
		  activo = (verificacion_codigo_hash = $2),
		  verificacion_pendiente = (verificacion_codigo_hash <> $2),
		  correo_verificado_en = CASE WHEN verificacion_codigo_hash = $2 THEN now() ELSE correo_verificado_en END,
		  verificacion_codigo_hash = CASE WHEN verificacion_codigo_hash = $2 THEN NULL ELSE verificacion_codigo_hash END
		WHERE correo = $1 AND verificacion_pendiente AND NOT activo
		  AND verificacion_codigo_hash IS NOT NULL AND verificacion_expira_en > now()
		  AND verificacion_intentos < 5
		RETURNING activo`, correo, hashActivacion(correo, datos.Codigo)).Scan(&correcto)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !correcto) {
		c.fallo(http.StatusBadRequest, "El código es inválido o expiró. Puedes solicitar otro.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]string{"mensaje": "Correo verificado. Tu cuenta está activa y ya puedes iniciar sesión."})
}

// ReactivarUsuario inicia una nueva verificación; no habilita directamente la cuenta.
func (c *AuthController) ReactivarUsuario() {
	db, id, ok := c.usuarioEditable()
	if !ok {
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
	ctx := c.Ctx.Request.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	defer tx.Rollback()
	var correo string
	err = tx.QueryRowContext(ctx, `SELECT correo FROM seguridad.usuario
		WHERE id = $1 AND NOT es_superadmin AND ($2 OR (id_empresa=$3 AND id_rol NOT IN (SELECT id FROM seguridad.rol WHERE nombre='Administrador'))) AND NOT activo AND NOT verificacion_pendiente FOR UPDATE`, id, ambito.De(ctx).Super, ambito.De(ctx).Empresa).Scan(&correo)
	if err != nil {
		<-enviosRecuperacion
		if errors.Is(err, sql.ErrNoRows) {
			c.fallo(http.StatusConflict, "La cuenta no está desactivada o no existe.")
			return
		}
		c.falloBD(err)
		return
	}
	_, err = tx.ExecContext(ctx, `UPDATE seguridad.usuario SET
		verificacion_pendiente = true, correo_verificado_en = NULL,
		verificacion_codigo_hash = $2, verificacion_expira_en = now() + interval '10 minutes',
		verificacion_intentos = 0, verificacion_solicitado_en = now(),
		verificacion_ventana_inicio = now(), verificacion_solicitudes = 1
		WHERE id = $1`, id, hashActivacion(correo, codigo))
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM seguridad.recuperacion_contrasena WHERE id_usuario = $1`, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	enviarActivacion(correo, codigo)
	c.responder(http.StatusAccepted, map[string]string{"mensaje": "Cuenta pendiente de verificación."})
}
