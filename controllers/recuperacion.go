package controllers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"regexp"
	"strings"

	"GESTOCK_MID/helpers/helpers"
	"GESTOCK_MID/models"
	"github.com/beego/beego/v2/client/orm"
	"golang.org/x/crypto/bcrypt"
)

var codigoValido = regexp.MustCompile(`^[0-9]{6}$`)
var enviosRecuperacion = make(chan struct{}, 10)

func hashCodigo(correo, codigo string) string {
	mac := hmac.New(sha256.New, []byte(os.Getenv("GESTOCK_RECOVERY_SECRET")))
	mac.Write([]byte(correo + ":" + codigo))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *AuthController) SolicitarRecuperacion() {
	if !helpers.CorreoConfigurado() || len(os.Getenv("GESTOCK_RECOVERY_SECRET")) < 32 {
		c.fallo(http.StatusServiceUnavailable, "La recuperación por correo aún no está configurada.")
		return
	}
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
	select {
	case enviosRecuperacion <- struct{}{}:
	default:
		c.fallo(http.StatusServiceUnavailable, "Inténtalo nuevamente en unos minutos.")
		return
	}
	numero, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	codigo := fmt.Sprintf("%06d", numero.Int64())
	db, err := orm.GetDB()
	if err != nil {
		<-enviosRecuperacion
		c.falloBD(err)
		return
	}
	var id int
	err = db.QueryRowContext(c.Ctx.Request.Context(), `
		INSERT INTO seguridad.recuperacion_contrasena AS r
			(id_usuario, codigo_hash, codigo_expira_en, solicitado_en, ventana_inicio)
		SELECT id, $2, now() + interval '10 minutes', now(), now()
		FROM seguridad.usuario WHERE correo = $1 AND activo
		ON CONFLICT (id_usuario) DO UPDATE SET
		  codigo_hash = EXCLUDED.codigo_hash, codigo_expira_en = EXCLUDED.codigo_expira_en,
		  intentos = 0, solicitado_en = now(), token_hash = NULL, token_expira_en = NULL,
		  solicitudes = CASE WHEN r.ventana_inicio <= now() - interval '1 hour' THEN 1 ELSE r.solicitudes + 1 END,
		  ventana_inicio = CASE WHEN r.ventana_inicio <= now() - interval '1 hour' THEN now() ELSE r.ventana_inicio END
		WHERE r.solicitado_en <= now() - interval '1 minute'
		  AND (r.ventana_inicio <= now() - interval '1 hour' OR r.solicitudes < 5)
		RETURNING id_usuario`, correo, hashCodigo(correo, codigo)).Scan(&id)
	if err != nil {
		<-enviosRecuperacion
		if !errors.Is(err, sql.ErrNoRows) {
			c.falloBD(err)
			return
		}
	} else {
		go func() {
			defer func() { <-enviosRecuperacion }()
			if err := helpers.EnviarCorreoVerificacion(correo, codigo); err != nil {
				log.Printf("Recuperación: no se pudo entregar correo: %v", err)
			} else {
				log.Print("Recuperación: mensaje aceptado por SMTP.")
			}
		}()
	}
	c.responder(http.StatusAccepted, map[string]string{"mensaje": "Si el correo está registrado, recibirás un código. Espera un minuto antes de pedir otro."})
}

func (c *AuthController) VerificarRecuperacion() {
	if len(os.Getenv("GESTOCK_RECOVERY_SECRET")) < 32 {
		c.fallo(http.StatusServiceUnavailable, "La recuperación por correo aún no está configurada.")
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
	token, err := tokenNuevo()
	if err != nil {
		c.falloBD(err)
		return
	}
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	var correcto bool
	err = db.QueryRowContext(c.Ctx.Request.Context(), `
		UPDATE seguridad.recuperacion_contrasena r SET
		  intentos = r.intentos + 1,
		  codigo_hash = CASE WHEN r.codigo_hash = $2 THEN NULL ELSE r.codigo_hash END,
		  token_hash = CASE WHEN r.codigo_hash = $2 THEN $3 ELSE NULL END,
		  token_expira_en = CASE WHEN r.codigo_hash = $2 THEN now() + interval '10 minutes' ELSE NULL END
		FROM seguridad.usuario u
		WHERE u.id = r.id_usuario AND u.correo = $1 AND u.activo
		  AND r.codigo_hash IS NOT NULL AND r.codigo_expira_en > now() AND r.intentos < 5
		RETURNING COALESCE(r.token_hash = $3, false)`, correo, hashCodigo(correo, datos.Codigo), hashToken(token)).Scan(&correcto)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !correcto) {
		c.fallo(http.StatusBadRequest, "El código es inválido o expiró. Solicita otro si agotaste los intentos.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]string{"resetToken": token})
}

func (c *AuthController) RestablecerContrasena() {
	var datos struct {
		Token    string `json:"resetToken"`
		Password string `json:"password"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil || len(datos.Token) != 64 || !models.ValidarClaveNueva(datos.Password) {
		c.fallo(http.StatusBadRequest, "Usa mínimo 8 caracteres, una mayúscula, una minúscula, un número y un símbolo (máximo 72 bytes), y un código vigente.")
		return
	}
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	ctx := c.Ctx.Request.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		c.falloBD(err)
		return
	}
	defer tx.Rollback()
	var id int
	err = tx.QueryRowContext(ctx, `
		UPDATE seguridad.recuperacion_contrasena SET token_hash = NULL, token_expira_en = NULL
		WHERE token_hash = $1 AND token_expira_en > now()
		RETURNING id_usuario`, hashToken(datos.Token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(http.StatusBadRequest, "La autorización expiró. Solicita un nuevo código.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(datos.Password), bcrypt.DefaultCost)
	if err != nil {
		c.falloBD(err)
		return
	}
	resultado, err := tx.ExecContext(ctx, `UPDATE seguridad.usuario SET contrasena_hash = $1 WHERE id = $2 AND activo`, string(hash), id)
	if err != nil {
		c.falloBD(err)
		return
	}
	n, err := resultado.RowsAffected()
	if err != nil {
		c.falloBD(err)
		return
	}
	if n != 1 {
		c.fallo(http.StatusBadRequest, "La autorización expiró. Solicita un nuevo código.")
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE seguridad.sesion SET revocada_en = now() WHERE id_usuario = $1 AND revocada_en IS NULL`, id); err != nil {
		c.falloBD(err)
		return
	}
	if err := tx.Commit(); err != nil {
		c.falloBD(err)
		return
	}
	c.responder(http.StatusOK, map[string]string{"mensaje": "Contraseña actualizada. Inicia sesión con la nueva contraseña."})
}
