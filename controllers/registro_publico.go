package controllers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"GESTOCK_MID/models"
	"github.com/beego/beego/v2/client/orm"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

var registroLimite = struct {
	sync.Mutex
	entradas map[string]struct {
		inicio time.Time
		n      int
	}
}{entradas: map[string]struct {
	inicio time.Time
	n      int
}{}}

func (c *AuthController) permitirRegistro() bool {
	if os.Getenv("GESTOCK_REGISTRO_PUBLICO") != "true" {
		c.fallo(503, "El registro público no está habilitado.")
		return false
	}
	host, _, err := net.SplitHostPort(c.Ctx.Request.RemoteAddr)
	if err != nil {
		host = c.Ctx.Request.RemoteAddr
	}
	registroLimite.Lock()
	defer registroLimite.Unlock()
	now := time.Now()
	for k, v := range registroLimite.entradas {
		if now.Sub(v.inicio) >= time.Hour {
			delete(registroLimite.entradas, k)
		}
	}
	v := registroLimite.entradas[host]
	if v.n >= 20 || len(registroLimite.entradas) >= 5000 {
		c.fallo(429, "Demasiados intentos de registro. Inténtalo más tarde.")
		return false
	}
	if v.n == 0 {
		v.inicio = now
	}
	v.n++
	registroLimite.entradas[host] = v
	return true
}

type perfilRegistro struct {
	RazonSocial    string `json:"razon_social"`
	Nit            string `json:"nit"`
	Matricula      string `json:"matricula_mercantil"`
	Domicilio      string `json:"domicilio"`
	Ciudad         string `json:"ciudad"`
	Departamento   string `json:"departamento"`
	Representante  string `json:"representante_legal"`
	Telefono       string `json:"telefono"`
	CorreoDatos    string `json:"correo_datos"`
	SitioWeb       string `json:"sitio_web"`
	CorreoContacto string `json:"correo_contacto"`
	Moneda         string `json:"moneda"`
	FormatoFecha   string `json:"formato_fecha"`
}

func (p *perfilRegistro) valido() bool {
	if p == nil {
		return false
	}
	campos := []*string{&p.RazonSocial, &p.Nit, &p.Matricula, &p.Domicilio, &p.Ciudad, &p.Departamento, &p.Representante, &p.Telefono, &p.CorreoDatos, &p.SitioWeb, &p.CorreoContacto, &p.Moneda, &p.FormatoFecha}
	for _, v := range campos {
		*v = strings.TrimSpace(*v)
		if len(*v) > 300 || strings.ContainsRune(*v, 0) {
			return false
		}
	}
	_, _, contacto := models.NormalizarIdentidad("Empresa", p.CorreoContacto)
	_, _, datos := models.NormalizarIdentidad("Empresa", p.CorreoDatos)
	if len([]rune(p.RazonSocial)) < 3 || p.Domicilio == "" || p.Ciudad == "" || p.Departamento == "" || p.Representante == "" || !contacto || !datos || !uno(p.Moneda, "COP", "USD", "EUR") || !uno(p.FormatoFecha, "DD/MM/YYYY", "YYYY-MM-DD", "MM/DD/YYYY") {
		return false
	}
	if p.SitioWeb != "" {
		u, e := url.ParseRequestURI(p.SitioWeb)
		if e != nil || u.Host == "" || !uno(u.Scheme, "http", "https") {
			return false
		}
	}
	return true
}

// Crear usuario y empresa dentro de una sola transacción, sin aceptar roles ni IDs del navegador.
func registrarEmpresa(ctx context.Context, tx *sql.Tx, nombre, correo, empresa, hash, codigo, sub string, perfil *perfilRegistro) (models.Cuenta, error) {
	var cuenta models.Cuenta
	var idEmpresa int
	var err error
	if perfil == nil {
		err = tx.QueryRowContext(ctx, `INSERT INTO empresa.empresa(nombre,correo,moneda,formato_fecha,configurada) VALUES($1,$2,'COP','DD/MM/YYYY',false) RETURNING id`, empresa, correo).Scan(&idEmpresa)
	} else {
		err = tx.QueryRowContext(ctx, `INSERT INTO empresa.empresa(nombre,correo,moneda,formato_fecha,configurada,razon_social,nit,matricula_mercantil,domicilio,ciudad,departamento,representante_legal,telefono,correo_datos,sitio_web)
 VALUES($1,$2,$3,$4,true,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`, empresa, perfil.CorreoContacto, perfil.Moneda, perfil.FormatoFecha, perfil.RazonSocial, perfil.Nit, perfil.Matricula, perfil.Domicilio, perfil.Ciudad, perfil.Departamento, perfil.Representante, perfil.Telefono, perfil.CorreoDatos, perfil.SitioWeb).Scan(&idEmpresa)
	}
	if err != nil {
		return cuenta, err
	}
	cuenta.EmpresaConfigurada = perfil != nil
	err = tx.QueryRowContext(ctx, `INSERT INTO seguridad.usuario(nombre,correo,contrasena_hash,id_rol,id_empresa,activo,verificacion_pendiente,verificacion_codigo_hash,verificacion_expira_en,verificacion_solicitado_en,verificacion_ventana_inicio,verificacion_solicitudes,correo_verificado_en,google_sub)
 SELECT $1,$2,$3,id,$4,$5='', $5<>'',NULLIF($5,''),CASE WHEN $5<>'' THEN now()+interval '10 minutes' END,CASE WHEN $5<>'' THEN now() END,CASE WHEN $5<>'' THEN now() END,CASE WHEN $5<>'' THEN 1 ELSE 0 END,CASE WHEN $5='' THEN now() END,NULLIF($6,'')
 FROM seguridad.rol WHERE nombre='Administrador'
 RETURNING id,nombre,correo,id_rol,activo,id_empresa,es_superadmin`, nombre, correo, hash, idEmpresa, codigo, sub).Scan(&cuenta.ID, &cuenta.Nombre, &cuenta.Email, &cuenta.RolID, &cuenta.Activo, &cuenta.EmpresaID, &cuenta.Superadmin)
	cuenta.Rol = "Administrador"
	cuenta.Permisos = permisosCuenta(cuenta.Rol, nil, false)
	return cuenta, err
}
func (c *AuthController) RegistroPublico() {
	if !c.permitirRegistro() {
		return
	}
	var d struct {
		Nombre   string          `json:"nombre"`
		Email    string          `json:"email"`
		Password string          `json:"password"`
		Empresa  string          `json:"empresa"`
		Perfil   *perfilRegistro `json:"perfil"`
	}
	if json.Unmarshal(c.Ctx.Input.RequestBody, &d) != nil {
		c.fallo(400, "Datos inválidos.")
		return
	}
	nombre, correo, ok := models.NormalizarIdentidad(d.Nombre, d.Email)
	empresa := strings.TrimSpace(d.Empresa)
	if !ok || !models.ValidarClaveNueva(d.Password) || len([]rune(empresa)) < 2 || len(empresa) > 200 || !d.Perfil.valido() {
		c.fallo(400, "Completa los datos y requisitos de contraseña.")
		return
	}
	if !c.prepararEnvioVerificacion() {
		return
	}
	codigo, e := generarCodigo()
	if e != nil {
		<-enviosRecuperacion
		c.falloBD(e)
		return
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(d.Password), bcrypt.DefaultCost)
	if e != nil {
		<-enviosRecuperacion
		c.falloBD(e)
		return
	}
	db, e := orm.GetDB()
	if e != nil {
		<-enviosRecuperacion
		c.falloBD(e)
		return
	}
	ctx := c.Ctx.Request.Context()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		<-enviosRecuperacion
		c.falloBD(e)
		return
	}
	defer tx.Rollback()
	_, e = registrarEmpresa(ctx, tx, nombre, correo, empresa, string(hash), hashActivacion(correo, codigo), "", d.Perfil)
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		<-enviosRecuperacion
		var pg *pq.Error
		if errors.As(e, &pg) && pg.Code == "23505" {
			c.responder(202, map[string]string{"mensaje": "Si el registro es nuevo, recibirás un código. Si ya tienes cuenta, inicia sesión o recupera tu contraseña."})
			return
		}
		c.falloBD(e)
		return
	}
	enviarActivacion(correo, codigo)
	c.responder(202, map[string]string{"mensaje": "Revisa tu correo para activar tu nueva cuenta."})
}
