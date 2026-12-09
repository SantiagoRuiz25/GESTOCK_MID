package controllers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"GESTOCK_MID/services"
	"github.com/beego/beego/v2/client/orm"
	beego "github.com/beego/beego/v2/server/web"
)

type MovimientosController struct{ beego.Controller }

func (c *MovimientosController) Listar()    { c.enviar(http.MethodGet, false, nil) }
func (c *MovimientosController) Productos() { c.enviar(http.MethodGet, true, nil) }
func (c *MovimientosController) Crear() {
	var datos map[string]any
	if json.Unmarshal(c.Ctx.Input.RequestBody, &datos) != nil || datos == nil {
		c.fallo(400, "JSON inválido")
		return
	}
	_, token, _ := strings.Cut(c.Ctx.Request.Header.Get("Authorization"), " ")
	db, err := orm.GetDB()
	if err != nil {
		c.fallo(500, "No se pudo verificar el responsable")
		return
	}
	var nombre string
	err = db.QueryRowContext(c.Ctx.Request.Context(), `SELECT u.nombre FROM seguridad.sesion s
 JOIN seguridad.usuario u ON u.id=s.id_usuario WHERE s.token_hash=$1 AND s.revocada_en IS NULL
 AND s.expira_en>now() AND s.acceso_expira_en>now() AND u.activo`, hashToken(token)).Scan(&nombre)
	if errors.Is(err, sql.ErrNoRows) {
		c.fallo(401, "No se pudo verificar la sesión")
		return
	}
	if err != nil {
		c.fallo(500, "No se pudo verificar el responsable")
		return
	}
	datos["responsable"] = nombre
	cuerpo, err := json.Marshal(datos)
	if err != nil {
		c.fallo(400, "Datos inválidos")
		return
	}
	c.enviar(http.MethodPost, false, cuerpo)
}
func (c *MovimientosController) enviar(metodo string, catalogo bool, cuerpo []byte) {
	status, datos, err := services.SolicitarMovimiento(c.Ctx.Request.Context(), metodo, catalogo, cuerpo)
	if err != nil {
		c.fallo(502, "No se pudo comunicar con el CRUD de movimientos")
		return
	}
	c.Ctx.Output.SetStatus(status)
	c.Data["json"] = datos
	_ = c.ServeJSON()
}
func (c *MovimientosController) fallo(status int, mensaje string) {
	c.Ctx.Output.SetStatus(status)
	c.Data["json"] = map[string]any{"Status": status, "Success": false, "Message": mensaje, "mensaje": mensaje}
	_ = c.ServeJSON()
}
