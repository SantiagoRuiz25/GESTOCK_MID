package helpers

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strings"
	"time"
)

func CorreoConfigurado() bool {
	return os.Getenv("GESTOCK_SMTP_USER") != "" && os.Getenv("GESTOCK_SMTP_PASSWORD") != ""
}

func EnviarCorreoVerificacion(destinatario, codigo string) error {
	return enviarCorreo(destinatario, "Gestock - Codigo de recuperacion",
		fmt.Sprintf("Tu codigo de recuperacion de Gestock es: %s\r\nVence en 10 minutos. Si no lo solicitaste, ignora este correo.", codigo))
}

func EnviarCorreoActivacion(destinatario, codigo string) error {
	return enviarCorreo(destinatario, "Gestock - Verificacion de correo",
		fmt.Sprintf("Tu codigo de activacion de Gestock es: %s\r\nVence en 10 minutos. Si no solicitaste una cuenta, ignora este correo.", codigo))
}

func EnviarCorreoLogin(destinatario, codigo string) error {
	return enviarCorreo(destinatario, "Gestock - Codigo de inicio de sesion", fmt.Sprintf("Tu codigo de inicio de sesion de Gestock es: %s\r\nVence en 10 minutos. No compartas este codigo. Si no lo solicitaste, revisa la seguridad de tu cuenta.", codigo))
}

func EnviarCorreoPrueba(destinatario string) error {
	return enviarCorreo(destinatario, "Gestock - Prueba SMTP",
		"El MID de Gestock ha enviado este mensaje de prueba correctamente.")
}

// Registra la etapa y, cuando existe, el código SMTP sin incluir credenciales ni el contenido del mensaje.
func errorSMTP(etapa string, err error) error {
	var respuesta *textproto.Error
	if errors.As(err, &respuesta) {
		return fmt.Errorf("%s: SMTP %d", etapa, respuesta.Code)
	}
	var red net.Error
	if errors.As(err, &red) && red.Timeout() {
		return fmt.Errorf("%s: tiempo de espera agotado", etapa)
	}
	return fmt.Errorf("%s: %T", etapa, err)
}

func enviarCorreo(destinatario, asunto, cuerpo string) error {
	from := os.Getenv("GESTOCK_SMTP_USER")
	password := os.Getenv("GESTOCK_SMTP_PASSWORD")
	if !CorreoConfigurado() {
		return errors.New("SMTP no configurado")
	}
	for _, correo := range []string{from, destinatario} {
		direccion, err := mail.ParseAddress(correo)
		if err != nil || direccion.Address != correo || strings.ContainsAny(correo, "\r\n") {
			return errors.New("correo inválido")
		}
	}
	host := os.Getenv("GESTOCK_SMTP_HOST")
	if host == "" {
		host = "smtp.gmail.com"
	}
	port := os.Getenv("GESTOCK_SMTP_PORT")
	if port == "" {
		port = "587"
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 10*time.Second)
	if err != nil {
		return fmt.Errorf("Conexión TCP a %s:%s: %w", host, port, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		return errorSMTP("Tiempo de espera", err)
	}
	configTLS := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	// El puerto 465 usa TLS desde el primer byte; 587 negocia STARTTLS.
	tlsImplicito := port == "465" || os.Getenv("GESTOCK_SMTP_MODE") == "tls"
	if tlsImplicito {
		conexionTLS := tls.Client(conn, configTLS)
		if err := conexionTLS.Handshake(); err != nil {
			return errorSMTP("Cifrado TLS", err)
		}
		conn = conexionTLS
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return errorSMTP("Saludo del servidor", err)
	}
	defer client.Close()
	if !tlsImplicito {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("el servidor SMTP no ofrece STARTTLS")
		}
		if err := client.StartTLS(configTLS); err != nil {
			return errorSMTP("Cifrado STARTTLS", err)
		}
	}
	if err := client.Auth(smtp.PlainAuth("", from, password, host)); err != nil {
		return errorSMTP("Autenticación SMTP", err)
	}
	if err := client.Mail(from); err != nil {
		return errorSMTP("Remitente", err)
	}
	if err := client.Rcpt(destinatario); err != nil {
		return errorSMTP("Destinatario", err)
	}
	writer, err := client.Data()
	if err != nil {
		return errorSMTP("Inicio del mensaje", err)
	}
	_, err = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n", from, destinatario, asunto, cuerpo)
	if err != nil {
		return errorSMTP("Escritura del mensaje", err)
	}
	if err := writer.Close(); err != nil {
		return errorSMTP("Aceptación del mensaje", err)
	}
	// El servidor confirmó el mensaje con 250; QUIT solo termina la conexión.
	_ = client.Quit()
	return nil
}
