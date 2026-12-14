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
	"unicode"
	"unicode/utf8"
)

// Passwords are stored as "pbkdf2-sha256$<iterations>$<salt>$<key>"; the
// iteration count travels with the hash so it can be raised later.
const (
	passwordIterations = 600_000 // OWASP's 2023 figure for PBKDF2-SHA256
	passwordKeyLen     = 32
	passwordScheme     = "pbkdf2-sha256"
	// MinPasswordLen is the shortest password accepted; PasswordProblem adds the character rules.
	MinPasswordLen = 8
	// MaxPasswordLen bounds the work one request can ask the hash to do.
	MaxPasswordLen = 256
)

// PasswordProblem says what a new password is missing, or "" if it's acceptable:
// 8+ characters, not only spaces, an uppercase and a lowercase letter, a digit and a symbol.
// Only new passwords are checked; sign-in accepts whatever was set before.
func PasswordProblem(pw string) string {
	var upper, lower, digit, symbol bool
	for _, r := range pw {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		case !unicode.IsSpace(r) && !unicode.IsLetter(r):
			symbol = true
		}
	}
	switch {
	case utf8.RuneCountInString(pw) < MinPasswordLen:
		return "use at least 8 characters"
	case len(pw) > MaxPasswordLen:
		return "use at most 256 characters"
	case strings.TrimSpace(pw) == "":
		return "a password can't be only spaces"
	case !upper:
		return "add an uppercase letter"
	case !lower:
		return "add a lowercase letter"
	case !digit:
		return "add a number"
	case !symbol:
		return "add a symbol, like ! or #"
	}
	return ""
}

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

// dummyHash keeps unknown-email logins as slow as wrong-password ones, so
// timing does not reveal which accounts exist.
var dummyHash, _ = HashPassword("cortex-no-such-account")

// CheckNoPassword spends the same time as a real check and returns false.
func CheckNoPassword(password string) bool {
	CheckPassword(dummyHash, password)
	return false
}
