package routers

import (
	"GESTOCK_MID/controllers"
	beego "github.com/beego/beego/v2/server/web"
)

func init() {
	beego.Router("/v1/auth/google/desafio", &controllers.AuthController{}, "post:GoogleDesafio")
	beego.Router("/v1/auth/google/login", &controllers.AuthController{}, "post:GoogleLogin")
}
