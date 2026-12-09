package controllers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"GESTOCK_MID/helpers/googleid"
	"GESTOCK_MID/models"
	"github.com/beego/beego/v2/client/orm"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

const googleCookie = "gestock_google_nonce"

var googleChallenges = struct {
	sync.Mutex
	pendientes map[string]time.Time
}{pendientes: map[string]time.Time{}}

func googleClientID() string { return strings.TrimSpace(os.Getenv("GESTOCK_GOOGLE_CLIENT_ID")) }

func (c *AuthController) GoogleDesafio() {
	id := googleClientID()
	if id == "" {
		c.fallo(503, "El acceso con Google todavía no está configurado.")
		return
	}
	nonce, err := tokenNuevo()
	if err != nil {
		c.falloBD(err)
		return
	}
	googleChallenges.Lock()
	now := time.Now()
	for k, v := range googleChallenges.pendientes {
		if !v.After(now) {
			delete(googleChallenges.pendientes, k)
		}
	}
	if len(googleChallenges.pendientes) >= 2048 {
		googleChallenges.Unlock()
		c.fallo(429, "Inténtalo de nuevo en unos minutos.")
		return
	}
	if anterior, e := c.Ctx.Request.Cookie(googleCookie); e == nil {
		delete(googleChallenges.pendientes, anterior.Value)
	}
	googleChallenges.pendientes[nonce] = now.Add(5 * time.Minute)
	googleChallenges.Unlock()
	c.googleCookie(nonce, 300)
	c.responder(200, map[string]string{"clientId": id, "nonce": nonce})
}
func (c *AuthController) googleCookie(value string, age int) {
	http.SetCookie(c.Ctx.ResponseWriter, &http.Cookie{Name: googleCookie, Value: value, Path: "/v1/auth/google", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: c.Ctx.Request.TLS != nil || os.Getenv("GESTOCK_GOOGLE_SECURE_COOKIE") == "true"})
}
func consumirGoogle(nonce string) bool {
	googleChallenges.Lock()
	defer googleChallenges.Unlock()
	exp, ok := googleChallenges.pendientes[nonce]
	delete(googleChallenges.pendientes, nonce)
	return ok && time.Now().Before(exp)
}
func (c *AuthController) GoogleLogin() {
	id := googleClientID()
	if id == "" {
		c.fallo(503, "El acceso con Google todavía no está configurado.")
		return
	}
	var d struct {
		Credential string `json:"credential"`
		Password   string `json:"password"`
	}
	if !strings.HasPrefix(c.Ctx.Request.Header.Get("Content-Type"), "application/json") || json.Unmarshal(c.Ctx.Input.RequestBody, &d) != nil || len(d.Credential) > 16000 || len(d.Password) > 72 {
		c.fallo(400, "Solicitud de Google inválida.")
		return
	}
	cookie, err := c.Ctx.Request.Cookie(googleCookie)
	if err != nil || !consumirGoogle(cookie.Value) {
		c.fallo(401, "El intento de Google expiró. Vuelve a elegir la cuenta.")
		return
	}
	c.googleCookie("", -1)
	ctx := c.Ctx.Request.Context()
	claims, err := googleid.Verify(ctx, d.Credential, id, cookie.Value)
	if err != nil {
		if errors.Is(err, googleid.ErrUnavailable) {
			c.fallo(503, "Google no está disponible. Usa tu contraseña o vuelve a intentar.")
			return
		}
		c.fallo(401, "No se pudo verificar la cuenta de Google.")
		return
	}
	correo := strings.ToLower(strings.TrimSpace(claims.Email))
	db, err := orm.GetDB()
	if err != nil {
		c.falloBD(err)
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		c.falloBD(err)
		return
	}
	defer tx.Rollback()
	var cuenta models.Cuenta
	var hash string
	var sub sql.NullString
	var permisos pq.StringArray
	err = tx.QueryRowContext(ctx, `
 SELECT u.id,u.nombre,u.correo,r.nombre,r.id,u.activo,u.contrasena_hash,u.permisos_modulos,u.google_sub
 FROM seguridad.usuario u JOIN seguridad.rol r ON r.id=u.id_rol
 WHERE u.correo=$1 AND u.activo AND NOT u.verificacion_pendiente AND r.nombre='Administrador'
 FOR UPDATE OF u`, correo).Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.Rol, &cuenta.RolID, &cuenta.Activo, &hash, &permisos, &sub)
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(403, "Google está reservado para cuentas administradoras activas.")
		return
	}
	if err != nil {
		c.falloBD(err)
		return
	}
	if sub.Valid && sub.String != claims.Subject {
		c.fallo(403, "Esta cuenta está vinculada a otra identidad de Google.")
		return
	}
	// La primera vinculación exige contraseña local: no basta con conocer un correo.
	if !sub.Valid {
		if d.Password == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(d.Password)) != nil {
			c.fallo(403, "Para vincular Google por primera vez, introduce tu contraseña de GESTOCK y vuelve a elegir la cuenta.")
			return
		}
		if _, err = tx.ExecContext(ctx, "UPDATE seguridad.usuario SET google_sub=$1 WHERE id=$2 AND google_sub IS NULL", claims.Subject, cuenta.ID); err != nil {
			var pqErr *pq.Error
			if errors.As(err, &pqErr) && pqErr.Code == "23505" {
				c.fallo(403, "Esta identidad de Google ya está vinculada.")
				return
			}
			c.falloBD(err)
			return
		}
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
	_, err = tx.ExecContext(ctx, `INSERT INTO seguridad.sesion(id_usuario,token_hash,refresh_hash,navegador,acceso_expira_en,expira_en) VALUES($1,$2,$3,$4,now()+`+vencimientoAcceso+`,now()+`+vencimientoSesion+`)`, cuenta.ID, hashToken(acceso), hashToken(refresh), string(agente))
	if err != nil {
		c.falloBD(err)
		return
	}
	if err = tx.Commit(); err != nil {
		c.falloBD(err)
		return
	}
	cuenta.Permisos = permisosEfectivos(cuenta.Rol, permisos)
	c.responder(200, map[string]any{"accessToken": acceso, "refreshToken": refresh, "usuario": cuenta})
}
