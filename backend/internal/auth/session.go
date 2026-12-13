package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// Cookie names. Sessions are persisted in the api package; this package owns
// the token hashing.
const (
	// SessionCookieName carries the session token.
	SessionCookieName = "cortex_session"
	// StateCookieName carries "state.verifier" from login redirect to callback.
	StateCookieName = "cortex_oauth_state"
	// ConnectStateCookieName is the same for the Gmail connect flow (no nonce).
	// A distinct name and path avoid colliding with a concurrent login.
	ConnectStateCookieName = "cortex_connect_state"
)

// NewSessionToken returns a random token for the cookie and its SHA-256 for
// the database, so a DB leak does not yield valid cookies.
func NewSessionToken() (token string, hash []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("auth: generate session token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashSessionToken(token), nil
}

// HashSessionToken maps a cookie token to its database representation.
func HashSessionToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
