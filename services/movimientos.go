package services

import (
	"context"
	"encoding/json"
)

func SolicitarMovimiento(ctx context.Context, metodo string, catalogo bool, cuerpo []byte) (int, json.RawMessage, error) {
	ruta := "/v1/movimientos"
	if catalogo {
		ruta += "/productos"
	}
	return solicitarCRUD(ctx, metodo, ruta, 0, cuerpo)
}
