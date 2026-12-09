package controllers

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/beego/beego/v2/client/orm"
	beego "github.com/beego/beego/v2/server/web"
	beegocontext "github.com/beego/beego/v2/server/web/context"
	"github.com/lib/pq"
)

var permisosCatalogo = []string{"panel", "empresas", "inventario", "recepcion", "historial", "auditorias", "usuarios", "programacion", "incidencias", "reportes", "configuracion"}

func permisosRol(rol string) []string {
	switch rol {
	case "Administrador":
		return append([]string{}, permisosCatalogo...)
	case "Supervisor":
		return []string{"panel", "inventario", "recepcion", "historial", "programacion", "incidencias", "reportes", "configuracion"}
	case "Operario", "Operador":
		return []string{"inventario", "recepcion", "incidencias", "configuracion"}
	case "Auditor":
		return []string{"panel", "inventario", "historial", "auditorias", "reportes", "configuracion"}
	case "Técnico de Mantenimiento", "Técnico Mantenimiento":
		return []string{"inventario", "historial", "programacion", "incidencias", "configuracion"}
	default:
		return []string{}
	}
}

func contienePermiso(lista []string, permiso string) bool {
	for _, item := range lista {
		if item == permiso {
			return true
		}
	}
	return false
}

func permisosEfectivos(rol string, personalizados pq.StringArray) []string {
	if rol == "Administrador" || personalizados == nil {
		return permisosRol(rol)
	}
	lista := []string{}
	for _, item := range permisosCatalogo {
		if item != "usuarios" && contienePermiso(personalizados, item) {
			lista = append(lista, item)
		}
	}
	return lista
}

func permisosValidos(lista []string) bool {
	vistos := map[string]bool{}
	for _, p := range lista {
		if p == "usuarios" || !contienePermiso(permisosCatalogo, p) || vistos[p] {
			return false
		}
		vistos[p] = true
	}
	return true
}

func permisoRuta(path, metodo string) (string, bool) {
	switch path {
	case "/v1/auth/login", "/v1/auth/google/desafio", "/v1/auth/google/login", "/v1/usuarios/login", "/v1/auth/refresh",
		"/v1/auth/logout", "/v1/usuarios/logout",
		"/v1/auth/recuperacion/solicitar", "/v1/auth/recuperacion/verificar", "/v1/auth/recuperacion/restablecer",
		"/v1/auth/verificacion/reenviar", "/v1/auth/verificacion/confirmar":
		if metodo == http.MethodPost {
			return "", false
		}
	}
	switch path {
	case "/v1/sesiones", "/v1/usuarios/sesiones":
		return "", true
	}
	if strings.HasPrefix(path, "/v1/usuarios/sesiones/") || strings.HasPrefix(path, "/v1/logout/") {
		return "", true
	}
	partes := strings.Split(strings.TrimPrefix(path, "/v1/"), "/")
	switch partes[0] {
	case "panel":
		return "panel", true
	case "empresa", "empresas":
		return "empresas", true
	case "bodega", "bodegas", "categorias", "productos", "inventario":
		return "inventario", true
	case "operacion", "operaciones":
		if metodo == http.MethodGet || metodo == http.MethodHead {
			return "historial", true
		}
		return "recepcion", true
	case "recepcion":
		return "recepcion", true
	case "historial", "historial-logistico":
		return "historial", true
	case "auditoria", "auditorias":
		return "auditorias", true
	case "usuarios", "roles":
		return "usuarios", true
	case "mantenimiento", "mantenimientos", "programacion":
		return "programacion", true
	case "incidencia", "incidencias":
		return "incidencias", true
	case "reportes":
		return "reportes", true
	case "configuracion":
		return "configuracion", true
	default:
		return "usuarios", true // nuevas rutas no catalogadas: solo administrador hasta asignarlas
	}
}

func filtroPermisos(ctx *beegocontext.Context) {
	if ctx.Request.Method == http.MethodOptions {
		return
	}
	path := strings.TrimRight(ctx.Request.URL.Path, "/")
	permiso, necesitaAuth := permisoRuta(path, ctx.Request.Method)
	if !necesitaAuth {
		return
	}
	responder := func(status int, mensaje string) {
		ctx.Output.Header("Cache-Control", "no-store")
		ctx.Output.SetStatus(status)
		_ = ctx.Output.JSON(map[string]any{"status": status, "mensaje": mensaje}, false, false)
	}
	esquema, token, _ := strings.Cut(ctx.Request.Header.Get("Authorization"), " ")
	if !strings.EqualFold(esquema, "Bearer") || len(token) != 64 {
		responder(401, "Inicia sesión para continuar.")
		return
	}
	db, err := orm.GetDB()
	if err != nil {
		responder(500, "No se pudo verificar el acceso.")
		return
	}
	var rol string
	var permisos pq.StringArray
	err = db.QueryRowContext(ctx.Request.Context(), `
        UPDATE seguridad.sesion s SET ultima_actividad = now()
        FROM seguridad.usuario u JOIN seguridad.rol r ON r.id = u.id_rol
        WHERE s.token_hash = $1 AND s.revocada_en IS NULL
          AND s.expira_en > now() AND s.acceso_expira_en > now()
          AND u.id = s.id_usuario AND u.activo
        RETURNING r.nombre, u.permisos_modulos`, hashToken(token)).Scan(&rol, &permisos)
	if errors.Is(err, sql.ErrNoRows) {
		responder(401, "La sesión expiró.")
		return
	}
	if err != nil {
		responder(500, "No se pudo verificar el acceso.")
		return
	}
	if permiso != "" && !contienePermiso(permisosEfectivos(rol, permisos), permiso) {
		responder(403, "No tienes permiso para acceder a este módulo.")
	}
}

func init() { beego.InsertFilter("/v1/*", beego.BeforeExec, filtroPermisos) }
