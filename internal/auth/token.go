// Package auth holds the owner password and device token rules.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Client is the kind of program a device token was issued to.
type Client string

const (
	ClientApp       Client = "app"
	ClientDashboard Client = "dashboard"
	// ClientMCP is an outside assistant. It opens /mcp and nothing else.
	ClientMCP Client = "mcp"
)

// Valid reports whether a program can sign in as c with the password.
func (c Client) Valid() bool { return c == ClientApp || c == ClientDashboard }

// CanWrite reports whether the client may change data. The dashboard only reads.
func (c Client) CanWrite() bool { return c == ClientApp }

// Device is one signed-in client.
type Device struct {
	ID     int64
	Client Client
}

const maxDeviceNameRunes = 64

// DeviceName trims a name and reports whether the device list can show it. It
// refuses terminal control bytes.
func DeviceName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	control := func(r rune) bool { return r < 0x20 || r >= 0x7f && r < 0xa0 }
	return name, name != "" && utf8.RuneCountInString(name) <= maxDeviceNameRunes && !strings.ContainsFunc(name, control)
}

const (
	tokenPrefix = "hlt_"
	tokenBytes  = 32
)

// TokenHash is the only form of a token the server stores.
type TokenHash [sha256.Size]byte

func NewToken() (string, TokenHash) {
	raw := make([]byte, tokenBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read never returns an error
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return token, sha256.Sum256([]byte(token))
}

// RequestToken reads the hash of the single well-formed bearer token on r.
func RequestToken(r *http.Request) (TokenHash, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return TokenHash{}, false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return TokenHash{}, false
	}
	encoded, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(tokenBytes) {
		return TokenHash{}, false
	}
	return sha256.Sum256([]byte(token)), true
}
