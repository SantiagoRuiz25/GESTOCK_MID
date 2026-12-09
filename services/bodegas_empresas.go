package services

import (
	"context"
	"encoding/json"
	"net/http"
)

func SolicitarEmpresasBodega(ctx context.Context) (int, json.RawMessage, error) {
	return solicitarCRUD(ctx, http.MethodGet, "/v1/bodega/empresas", 0, nil)
}
