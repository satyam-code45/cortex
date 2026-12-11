package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// Passwords are stored as PBKDF2-SHA256 from the standard library, as
// "pbkdf2-sha256$<iterations>$<salt>$<key>". The iteration count travels with
// the hash, so raising it later leaves existing passwords verifiable.
const (
	passwordIterations = 600_000 // OWASP's 2023 figure for PBKDF2-SHA256
	passwordKeyLen     = 32
	passwordScheme     = "pbkdf2-sha256"
	// MinPasswordLen is the shortest password accepted. Length is the only
	// rule: composition rules make passwords harder to remember, not to guess.
	MinPasswordLen = 10
	// MaxPasswordLen bounds the work one request can ask the hash to do.
	MaxPasswordLen = 256
)

// HashPassword returns the storable form of a password.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, passwordKeyLen)
	if err != nil {
		return "", fmt.Errorf("auth: derive key: %w", err)
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", passwordScheme, passwordIterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// CheckPassword reports whether password matches stored. A malformed stored
// value never matches.
func CheckPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is checked against when an email has no password, so a wrong
// address takes as long to refuse as a wrong password and the response time
// does not say which accounts exist.
var dummyHash, _ = HashPassword("cortex-no-such-account")

// CheckNoPassword spends the same time as a real check and returns false.
func CheckNoPassword(password string) bool {
	CheckPassword(dummyHash, password)
	return false
}
