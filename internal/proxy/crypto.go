package proxy

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

var enc = base64.RawURLEncoding

func random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return enc.EncodeToString(b)
}
func hash(s string) string { h := sha256.Sum256([]byte(s)); return enc.EncodeToString(h[:]) }
func aead(server, client string) cipher.AEAD {
	h := hmac.New(sha256.New, []byte(server))
	h.Write([]byte("email-mcp-proxy-v1\x00" + client))
	b, _ := aes.NewCipher(h.Sum(nil))
	a, _ := cipher.NewGCM(b)
	return a
}
func seal(server, client, account string, b []byte) (string, error) {
	a := aead(server, client)
	n := make([]byte, a.NonceSize())
	if _, e := rand.Read(n); e != nil {
		return "", e
	}
	return enc.EncodeToString(a.Seal(n, n, b, []byte(account))), nil
}
func open(server, client, account, blob string) ([]byte, error) {
	a := aead(server, client)
	b, e := enc.DecodeString(blob)
	if e != nil || len(b) < a.NonceSize() {
		return nil, errors.New("invalid encrypted record")
	}
	return a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], []byte(account))
}
func capability(key string) string { return random() + "." + key }
func keyOf(token string) string    { _, k, _ := strings.Cut(token, "."); return k }
