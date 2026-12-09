package models

import (
	"strings"
	"testing"
)

func TestValidarClaveNueva(t *testing.T) {
	for _, v := range []string{"Clave-12", "Árbol1!a", "A1!bcdef"} {
		if !ValidarClaveNueva(v) {
			t.Errorf("contraseña de prueba válida rechazada")
		}
	}
	for _, v := range []string{"abc123!a", "ABC123!A", "Abcdefg!", "Abcdef12", "Ab1!abc", "Abcdef1 ", "Aa1!" + strings.Repeat("x", 69), "Áñ1!é"} {
		if ValidarClaveNueva(v) {
			t.Errorf("contraseña de prueba inválida aceptada")
		}
	}
}
func TestCorreoFormatoValido(t *testing.T) {
	for _, v := range []string{"usuario@example.test", "nombre+tag@dominio.co"} {
		if !CorreoFormatoValido(v) {
			t.Error("correo válido rechazado")
		}
	}
	for _, v := range []string{"usuario", "a@dominio", "@dominio.com", "a@.com", "a@@dominio.com", "a..b@dominio.com", "a@dominio-.com"} {
		if CorreoFormatoValido(v) {
			t.Error("correo inválido aceptado")
		}
	}
}
