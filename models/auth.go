package models

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"

	"github.com/beego/beego/v2/client/orm"
	"golang.org/x/crypto/bcrypt"
)

var ErrDatosUsuario = errors.New("nombre, correo, rol o contraseña inválidos")

type Cuenta struct {
	ID                     int      `json:"id"`
	Nombre                 string   `json:"nombre"`
	Email                  string   `json:"email"`
	Rol                    string   `json:"rol"`
	RolID                  int      `json:"rol_id"`
	Activo                 bool     `json:"activo"`
	Permisos               []string `json:"permisos"`
	EmpresaID              *int     `json:"empresa_id,omitempty"`
	EmpresaConfigurada     bool     `json:"empresa_configurada"`
	Superadmin             bool     `json:"superadmin"`
	PermisosPersonalizados bool     `json:"permisos_personalizados"`
}

type AltaCuenta struct {
	Nombre    string `json:"nombre"`
	Email     string `json:"email"`
	Password  string `json:"password"`
	Rol       string `json:"rol"`
	RolID     int    `json:"rol_id"`
	EmpresaID int    `json:"empresa_id"`
}

func CrearCuenta(ctx context.Context, datos AltaCuenta) (Cuenta, error) {
	return crearCuenta(ctx, datos, "")
}

func CrearCuentaPendiente(ctx context.Context, datos AltaCuenta, codigoHash string) (Cuenta, error) {
	if codigoHash == "" {
		return Cuenta{}, ErrDatosUsuario
	}
	return crearCuenta(ctx, datos, codigoHash)
}

func crearCuenta(ctx context.Context, datos AltaCuenta, codigoHash string) (Cuenta, error) {
	var cuenta Cuenta
	nombre, correo, valido := NormalizarIdentidad(datos.Nombre, datos.Email)
	if !valido || !ValidarClaveNueva(datos.Password) {
		return cuenta, ErrDatosUsuario
	}
	rol := strings.TrimSpace(datos.Rol)
	if rol == "Operador" {
		rol = "Operario"
	}
	if rol == "Técnico Mantenimiento" || rol == "TecnicoMantenimiento" {
		rol = "Técnico de Mantenimiento"
	}
	if rol == "" && datos.RolID <= 0 {
		return cuenta, ErrDatosUsuario
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(datos.Password), bcrypt.DefaultCost)
	if err != nil {
		return cuenta, err
	}
	db, err := orm.GetDB()
	if err != nil {
		return cuenta, err
	}
	err = db.QueryRowContext(ctx, `
		WITH nuevo AS (
			INSERT INTO seguridad.usuario (nombre, correo, contrasena_hash, id_rol, activo,
			    verificacion_pendiente, verificacion_codigo_hash, verificacion_expira_en,
			    verificacion_solicitado_en, verificacion_ventana_inicio, verificacion_solicitudes,id_empresa)
			SELECT $1, $2, $3, id, $6 = '', $6 <> '', NULLIF($6, ''),
			    CASE WHEN $6 <> '' THEN now() + interval '10 minutes' END,
			    CASE WHEN $6 <> '' THEN now() END,
			    CASE WHEN $6 <> '' THEN now() END,
			    CASE WHEN $6 <> '' THEN 1 ELSE 0 END, NULLIF($7,0)
			FROM seguridad.rol
			WHERE ($4 <> '' AND nombre = $4) OR ($4 = '' AND id = $5)
			RETURNING id, nombre, correo, id_rol, activo
		)
		SELECT n.id, n.nombre, n.correo, r.nombre, n.id_rol, n.activo
		FROM nuevo n JOIN seguridad.rol r ON r.id = n.id_rol`,
		nombre, correo, string(hash), rol, datos.RolID, codigoHash, datos.EmpresaID).
		Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.Rol, &cuenta.RolID, &cuenta.Activo)
	if errors.Is(err, sql.ErrNoRows) {
		return cuenta, ErrDatosUsuario
	}
	return cuenta, err
}

func NormalizarIdentidad(nombre, correo string) (string, string, bool) {
	nombre = strings.TrimSpace(nombre)
	correo = strings.ToLower(strings.TrimSpace(correo))
	direccion, err := mail.ParseAddress(correo)
	return nombre, correo, nombre != "" && len(nombre) <= 200 && len(correo) <= 254 &&
		err == nil && direccion.Address == correo && CorreoFormatoValido(correo)
}
