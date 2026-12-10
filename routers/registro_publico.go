package routers

import (
	"GESTOCK_MID/controllers"
	beego "github.com/beego/beego/v2/server/web"
)

func init() { beego.Router("/v1/auth/registro", &controllers.AuthController{}, "post:RegistroPublico") }
