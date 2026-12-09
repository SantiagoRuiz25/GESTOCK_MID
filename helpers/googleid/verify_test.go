package googleid

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := Claims{Issuer: "https://accounts.google.com", Audience: "client", Subject: "sub123", Email: "admin@example.test", EmailVerified: true, Expires: now.Add(time.Hour).Unix(), Issued: now.Unix(), Nonce: "nonce"}
	sign := func(c Claims) string {
		payload, _ := json.Marshal(c)
		data := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"test"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload)
		digest := sha256.Sum256([]byte(data))
		sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if e != nil {
			t.Fatal(e)
		}
		return data + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	source := func(context.Context, string) (*rsa.PublicKey, error) { return &key.PublicKey, nil }
	if c, e := verify(context.Background(), sign(base), "client", "nonce", now, source); e != nil || c.Subject != "sub123" {
		t.Fatalf("valid: %v", e)
	}
	for _, tc := range []struct {
		name string
		mod  func(*Claims)
	}{
		{"audience", func(c *Claims) { c.Audience = "other" }},
		{"issuer", func(c *Claims) { c.Issuer = "https://invalid.test" }},
		{"expiry", func(c *Claims) { c.Expires = now.Unix() }},
		{"nonce", func(c *Claims) { c.Nonce = "other" }},
		{"email", func(c *Claims) { c.EmailVerified = false }},
		{"subject", func(c *Claims) { c.Subject = "" }},
		{"azp", func(c *Claims) { c.AuthorizedParty = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mod(&c)
			if _, e := verify(context.Background(), sign(c), "client", "nonce", now, source); e == nil {
				t.Fatal("accepted invalid claim")
			}
		})
	}
	token := sign(base)
	i := len(token) - 20
	ch := "A"
	if token[i] == 'A' {
		ch = "B"
	}
	token = token[:i] + ch + token[i+1:]
	if _, e := verify(context.Background(), token, "client", "nonce", now, source); e == nil {
		t.Fatal("accepted modified signature")
	}
}
