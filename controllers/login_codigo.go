package controllers

import (
	"net"
	"sync"
	"time"
)

// Limita intentos por IP antes de consultar credenciales.
var loginLimite = struct {
	sync.Mutex
	entradas map[string]struct {
		inicio time.Time
		n      int
	}
}{entradas: map[string]struct {
	inicio time.Time
	n      int
}{}}

func (c *AuthController) permitirIntentoLogin() bool {
	host, _, e := net.SplitHostPort(c.Ctx.Request.RemoteAddr)
	if e != nil {
		host = c.Ctx.Request.RemoteAddr
	}
	loginLimite.Lock()
	defer loginLimite.Unlock()
	ahora := time.Now()
	for k, v := range loginLimite.entradas {
		if ahora.Sub(v.inicio) >= 10*time.Minute {
			delete(loginLimite.entradas, k)
		}
	}
	v := loginLimite.entradas[host]
	if v.n >= 120 || (v.n == 0 && len(loginLimite.entradas) >= 5000) {
		c.fallo(429, "Demasiados intentos. Espera unos minutos.")
		return false
	}
	if v.n == 0 {
		v.inicio = ahora
	}
	v.n++
	loginLimite.entradas[host] = v
	return true
}

// El código de inicio de sesión se retiró. Los desafíos anteriores no emiten sesiones.
func (c *AuthController) ConfirmarLogin() {
	c.fallo(410, "El código de inicio de sesión ya no se usa. Ingresa con tu correo y contraseña.")
}
