package routers

import (
	"GESTOCK_MID/controllers"
	beego "github.com/beego/beego/v2/server/web"
)

func init() {
	beego.Router("/v1/recepcion/movimientos", &controllers.MovimientosController{}, "get:Listar;post:Crear")
	beego.Router("/v1/recepcion/productos", &controllers.MovimientosController{}, "get:Productos")
	beego.Router("/v1/historial/movimientos", &controllers.MovimientosController{}, "get:Listar")
}
