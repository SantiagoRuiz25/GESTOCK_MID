// Package googleid verifies Google Identity Services ID tokens with Google's HTTPS public certificates.
package googleid

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrInvalid = errors.New("credencial de Google inválida")
var ErrUnavailable = errors.New("verificación de Google no disponible")

type Claims struct {
	HostedDomain    string `json:"hd"`
	Issuer          string `json:"iss"`
	Audience        string `json:"aud"`
	Subject         string `json:"sub"`
	Email           string `json:"email"`
	EmailVerified   bool   `json:"email_verified"`
	Expires         int64  `json:"exp"`
	Issued          int64  `json:"iat"`
	Nonce           string `json:"nonce"`
	AuthorizedParty string `json:"azp"`
}
type header struct {
	Algorithm string `json:"alg"`
	Kid       string `json:"kid"`
}
type keySource func(context.Context, string) (*rsa.PublicKey, error)

func Verify(ctx context.Context, token, audience, nonce string) (Claims, error) {
	return verify(ctx, token, audience, nonce, time.Now(), googleKey)
}
func verify(ctx context.Context, token, audience, nonce string, now time.Time, source keySource) (Claims, error) {
	var c Claims
	if len(token) > 16000 || audience == "" || nonce == "" {
		return c, ErrInvalid
	}
	p := strings.Split(token, ".")
	if len(p) != 3 {
		return c, ErrInvalid
	}
	raw := base64.RawURLEncoding
	hBytes, e := raw.DecodeString(p[0])
	if e != nil {
		return c, ErrInvalid
	}
	var h header
	if json.Unmarshal(hBytes, &h) != nil || h.Algorithm != "RS256" || len(h.Kid) == 0 || len(h.Kid) > 200 {
		return c, ErrInvalid
	}
	payload, e := raw.DecodeString(p[1])
	if e != nil || json.Unmarshal(payload, &c) != nil {
		return Claims{}, ErrInvalid
	}
	// Reject obviously invalid claims before fetching keys. Never trust them until signature verification.
	if (c.Issuer != "accounts.google.com" && c.Issuer != "https://accounts.google.com") || c.Audience != audience ||
		(c.AuthorizedParty != "" && c.AuthorizedParty != audience) || c.Expires <= now.Unix() || c.Issued <= 0 || c.Issued > now.Add(time.Minute).Unix() ||
		c.Expires <= c.Issued || c.Nonce != nonce || c.Subject == "" || len(c.Subject) > 255 || !c.EmailVerified || len(c.Email) > 254 || c.Email == "" {
		return Claims{}, ErrInvalid
	}
	sig, e := raw.DecodeString(p[2])
	if e != nil {
		return Claims{}, ErrInvalid
	}
	key, e := source(ctx, h.Kid)
	if e != nil {
		return Claims{}, e
	}
	digest := sha256.Sum256([]byte(p[0] + "." + p[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) != nil {
		return Claims{}, ErrInvalid
	}
	return c, nil
}

var certCache struct {
	sync.Mutex
	keys    map[string]*rsa.PublicKey
	expires time.Time
}
var client = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func googleKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	certCache.Lock()
	defer certCache.Unlock()
	if time.Now().Before(certCache.expires) {
		if key := certCache.keys[kid]; key != nil {
			return key, nil
		}
		return nil, ErrInvalid
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v1/certs", nil)
	if e != nil {
		return nil, ErrUnavailable
	}
	res, e := client.Do(req)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrUnavailable
	}
	var certs map[string]string
	if json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&certs) != nil {
		return nil, ErrUnavailable
	}
	keys := map[string]*rsa.PublicKey{}
	for id, s := range certs {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			continue
		}
		cert, e := x509.ParseCertificate(block.Bytes)
		if e != nil {
			continue
		}
		if key, ok := cert.PublicKey.(*rsa.PublicKey); ok && key.N.BitLen() >= 2048 {
			keys[id] = key
		}
	}
	if len(keys) == 0 {
		return nil, ErrUnavailable
	}
	ttl := time.Duration(0)
	for _, directive := range strings.Split(res.Header.Get("Cache-Control"), ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(directive), "max-age="); ok {
			if n, e := strconv.Atoi(v); e == nil && n > 0 && n <= 86400 {
				ttl = time.Duration(n) * time.Second
			}
		}
	}
	certCache.keys = keys
	certCache.expires = time.Now().Add(ttl)
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, ErrInvalid
}
