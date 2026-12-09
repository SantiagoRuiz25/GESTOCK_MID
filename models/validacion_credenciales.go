package models

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidarClaveNueva se utiliza al crear cuentas o cambiar la contraseña.
// No impone la nueva política a las contraseñas de cuentas existentes al iniciar sesión.
func ValidarClaveNueva(clave string) bool {
	if !utf8.ValidString(clave) || utf8.RuneCountInString(clave) < 8 || len(clave) > 72 {
		return false
	}
	var mayuscula, minuscula, numero, simbolo bool
	for _, r := range clave {
		mayuscula = mayuscula || unicode.IsUpper(r)
		minuscula = minuscula || unicode.IsLower(r)
		numero = numero || unicode.IsDigit(r)
		simbolo = simbolo || unicode.IsPunct(r) || unicode.IsSymbol(r)
	}
	return mayuscula && minuscula && numero && simbolo
}

var correoLocal = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+$")
var correoDominio = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func CorreoFormatoValido(correo string) bool {
	correo = strings.TrimSpace(correo)
	local, dominio, ok := strings.Cut(correo, "@")
	return ok && len(correo) <= 254 && len(local) <= 64 &&
		correoLocal.MatchString(local) && !strings.HasPrefix(local, ".") &&
		!strings.HasSuffix(local, ".") && !strings.Contains(local, "..") &&
		correoDominio.MatchString(dominio)
}
