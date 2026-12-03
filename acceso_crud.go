package main

import (
	"net/http"
	"net/url"
	"os"
	"strings"
)

// Envía la clave de servicio únicamente a la URL CRUD configurada o al CRUD local.
// Se eliminan cabeceras heredadas antes de cualquier redirección a otro host.
type transporteCRUD struct{ base http.RoundTripper }

func (t transporteCRUD) RoundTrip(req *http.Request) (*http.Response, error) {
	clon := req.Clone(req.Context())
	clon.Header.Del("X-Gestock-Internal")
	origen := strings.ToLower(req.URL.Scheme + "://" + req.URL.Host)
	local := origen == "http://127.0.0.1:8082" || origen == "http://localhost:8082"
	destino, err := url.Parse(os.Getenv("GESTOCK_CRUD_URL"))
	externo := err == nil && destino.Scheme == "https" && destino.Host != "" &&
		origen == strings.ToLower(destino.Scheme+"://"+destino.Host)
	if (local || externo) && strings.HasPrefix(req.URL.Path, "/v1/") {
		if clave := os.Getenv("GESTOCK_INTERNAL_KEY"); len(clave) >= 32 {
			clon.Header.Set("X-Gestock-Internal", clave)
		}
	}
	return t.base.RoundTrip(clon)
}
func init() { http.DefaultTransport = transporteCRUD{base: http.DefaultTransport} }
