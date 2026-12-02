package main

import (
	"context"
	"log"
	"os"

	"GESTOCK_MID/helpers/helpers"
	"GESTOCK_MID/models"
	_ "GESTOCK_MID/routers"

	beego "github.com/beego/beego/v2/server/web"
	beegocontext "github.com/beego/beego/v2/server/web/context"
	"github.com/beego/beego/v2/server/web/filter/cors"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "probar-correo" {
		if err := helpers.EnviarCorreoPrueba(os.Args[2]); err != nil {
			log.Fatal("Prueba SMTP fallida: ", err)
		}
		log.Print("SMTP: el servidor aceptó el correo de prueba.")
		return
	}
	if err := models.ConectarPostgres(); err != nil {
		panic(err)
	}
	if len(os.Args) == 2 && os.Args[1] == "crear-admin" {
		if _, err := models.CrearCuenta(context.Background(), models.AltaCuenta{
			Nombre: os.Getenv("GESTOCK_ADMIN_NOMBRE"), Email: os.Getenv("GESTOCK_ADMIN_CORREO"),
			Password: os.Getenv("GESTOCK_ADMIN_PASSWORD"), Rol: "Administrador",
		}); err != nil {
			log.Fatal("No se pudo crear la cuenta: ", err)
		}
		log.Print("Cuenta administradora creada.")
		return
	}
	beego.InsertFilter("*", beego.BeforeRouter, cors.Allow(&cors.Options{
		AllowOrigins: []string{"http://localhost:4200"},
		AllowMethods: []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders: []string{
			"Origin",
			"Content-Type",
			"Authorization",
			"Accept",
			"X-Requested-With",
			"X-Refresh-Token",
		},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))

	// Responder rápido a peticiones preflight OPTIONS
	beego.InsertFilter("*", beego.BeforeRouter, func(ctx *beegocontext.Context) {
		if ctx.Input.Method() == "OPTIONS" {
			ctx.Output.SetStatus(200)
			_ = ctx.Output.Body([]byte("ok"))
		}
	})

	beego.Run()
}
