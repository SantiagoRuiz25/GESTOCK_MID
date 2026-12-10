package routers

import (
	"GESTOCK_MID/controllers"
	beego "github.com/beego/beego/v2/server/web"
)

func init() {
	beego.Router("/v1/auditorias/registros", &controllers.ModulosEmpresaController{}, "get:Auditorias")
	beego.Router("/v1/programacion/registros", &controllers.ModulosEmpresaController{}, "get:Programacion;post:CrearProgramacion")
	beego.Router("/v1/incidencias/registros", &controllers.ModulosEmpresaController{}, "get:Incidencias;post:CrearIncidencia")
	beego.Router("/v1/reportes/datos", &controllers.ModulosEmpresaController{}, "get:Reportes")
}
