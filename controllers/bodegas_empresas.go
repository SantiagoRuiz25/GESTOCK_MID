package controllers

import (
	"GESTOCK_MID/services"
)

func (c *BodegasController) Empresas() {
	estado, datos, err := services.SolicitarEmpresasBodega(c.Ctx.Request.Context())
	if err != nil {
		c.responderErrorBodega(502, "No se pudo consultar las empresas")
		return
	}
	c.Ctx.Output.SetStatus(estado)
	c.Data["json"] = datos
	_ = c.ServeJSON()
}
