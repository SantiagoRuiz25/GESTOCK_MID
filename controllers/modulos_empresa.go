package controllers

import (
	"GESTOCK_MID/ambito"
	"database/sql"
	"encoding/json"
	"github.com/beego/beego/v2/client/orm"
	"github.com/beego/beego/v2/server/web"
	"log"
	"strings"
	"time"
)

type ModulosEmpresaController struct{ web.Controller }

func (c *ModulosEmpresaController) responder(status int, datos any) {
	c.Ctx.Output.SetStatus(status)
	c.Data["json"] = map[string]any{"Success": status < 400, "Status": status, "Data": datos}
	if status >= 400 {
		c.Data["json"] = map[string]any{"Success": false, "Status": status, "Message": datos}
	}
	_ = c.ServeJSON()
}
func (c *ModulosEmpresaController) consulta(q string) {
	a := ambito.De(c.Ctx.Request.Context())
	if !a.Super && a.Empresa <= 0 {
		c.responder(403, "Ámbito requerido")
		return
	}
	db, e := orm.GetDB()
	if e != nil {
		c.responder(500, "Base de datos no disponible")
		return
	}
	var datos []byte
	e = db.QueryRowContext(c.Ctx.Request.Context(), q, a.Super, a.Empresa).Scan(&datos)
	if e != nil {
		log.Print(e)
		c.responder(500, "No se pudieron consultar los registros")
		return
	}
	c.responder(200, json.RawMessage(datos))
}
func (c *ModulosEmpresaController) Auditorias() {
	c.consulta(`SELECT COALESCE(json_agg(t ORDER BY t.id DESC),'[]') FROM (
 SELECT id,usuario,accion,entidad,detalles,fecha AS "fechaHora",'Completado' AS estado
 FROM empresa.auditoria WHERE ($1 OR id_empresa=$2) ORDER BY id DESC LIMIT 1000) t`)
}
func (c *ModulosEmpresaController) Programacion() {
	c.consulta(`SELECT COALESCE(json_agg(t ORDER BY t.id DESC),'[]') FROM (SELECT id,equipo,tipo,fecha::text,estado FROM empresa.programacion WHERE ($1 OR id_empresa=$2)) t`)
}
func (c *ModulosEmpresaController) Incidencias() {
	c.consulta(`SELECT COALESCE(json_agg(t ORDER BY t.id DESC),'[]') FROM (SELECT id,titulo,prioridad,descripcion,reportado_por AS "reportadoPor",estado,fecha FROM empresa.incidencia WHERE ($1 OR id_empresa=$2)) t`)
}
func (c *ModulosEmpresaController) alta(q string, args ...any) {
	a := ambito.De(c.Ctx.Request.Context())
	if !a.Super && a.Empresa <= 0 {
		c.responder(403, "Ámbito requerido")
		return
	}
	db, e := orm.GetDB()
	if e != nil {
		c.responder(500, "Base de datos no disponible")
		return
	}
	ctx := c.Ctx.Request.Context()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		c.responder(500, "Base de datos no disponible")
		return
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT set_config('gestock.usuario',$1,true)", a.Nombre); e != nil {
		c.responder(500, "No se pudo guardar")
		return
	}
	var id int
	e = tx.QueryRowContext(ctx, q, append([]any{a.Empresa}, args...)...).Scan(&id)
	if e != nil {
		log.Print(e)
		if e == sql.ErrNoRows {
			c.responder(404, "Registro no encontrado")
		} else {
			c.responder(500, "No se pudo guardar")
		}
		return
	}
	if e = tx.Commit(); e != nil {
		c.responder(500, "No se pudo guardar")
		return
	}
	c.responder(201, map[string]int{"id": id})
}
func (c *ModulosEmpresaController) CrearProgramacion() {
	var d struct{ Equipo, Tipo, Fecha string }
	if json.Unmarshal(c.Ctx.Input.RequestBody, &d) != nil || strings.TrimSpace(d.Equipo) == "" || len(d.Equipo) > 200 || !uno(d.Tipo, "Preventivo", "Correctivo", "Predictivo") {
		c.responder(400, "Completa los datos")
		return
	}
	if _, e := time.Parse("2006-01-02", d.Fecha); e != nil {
		c.responder(400, "Fecha inválida")
		return
	}
	c.alta(`INSERT INTO empresa.programacion(id_empresa,equipo,tipo,fecha) VALUES(NULLIF($1,0),$2,$3,$4) RETURNING id`, strings.TrimSpace(d.Equipo), d.Tipo, d.Fecha)
}
func (c *ModulosEmpresaController) CrearIncidencia() {
	var d struct{ Titulo, Prioridad, Descripcion, Estado string }
	if json.Unmarshal(c.Ctx.Input.RequestBody, &d) != nil || strings.TrimSpace(d.Titulo) == "" || strings.TrimSpace(d.Descripcion) == "" || len(d.Titulo) > 200 || len(d.Descripcion) > 4000 || !uno(d.Prioridad, "Baja", "Media", "Alta", "Crítica") || !uno(d.Estado, "En Revisión", "Pendiente", "Resuelto") {
		c.responder(400, "Completa los datos")
		return
	}
	c.alta(`INSERT INTO empresa.incidencia(id_empresa,titulo,prioridad,descripcion,reportado_por,estado) VALUES(NULLIF($1,0),$2,$3,$4,$5,$6) RETURNING id`, strings.TrimSpace(d.Titulo), d.Prioridad, strings.TrimSpace(d.Descripcion), ambito.De(c.Ctx.Request.Context()).Nombre, d.Estado)
}
func uno(v string, opciones ...string) bool {
	for _, o := range opciones {
		if v == o {
			return true
		}
	}
	return false
}
func (c *ModulosEmpresaController) Reportes() {
	c.consulta(`SELECT json_build_object(
 'productos',COALESCE((SELECT json_agg(t) FROM (SELECT p.id,p.nombre,p.codigo,p.stock,p.precio::float8,p.id_bodega,c.nombre AS categoria FROM inventario.producto p JOIN inventario.bodega b ON p.id_bodega=b.id JOIN inventario.categoria c ON c.id=p.id_categoria WHERE p.activo AND b.activo AND ($1 OR b.id_empresa=$2)) t),'[]'),
 'bodegas',COALESCE((SELECT json_agg(t) FROM (SELECT id,nombre,ciudad,direccion,responsable,capacidad,activo FROM inventario.bodega WHERE ($1 OR id_empresa=$2)) t),'[]'),
 'movimientos',COALESCE((SELECT json_agg(t) FROM (SELECT m.tipo,m.cantidad,m.estado,COALESCE(m.nombre_producto,p.nombre) AS nombre,p.codigo FROM inventario.movimiento m JOIN inventario.producto p ON p.id=m.id_producto JOIN inventario.bodega b ON b.id=m.id_bodega JOIN inventario.bodega actual ON actual.id=p.id_bodega WHERE m.activo AND ($1 OR (b.id_empresa=$2 AND actual.id_empresa=$2))) t),'[]'))`)
}
