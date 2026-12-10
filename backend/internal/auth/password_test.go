package auth

import "testing"

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := HashPassword("correct horse battery")
	tests := []struct {
		name, stored, password string
		want                   bool
	}{
		{"right password", h, "correct horse battery", true},
		{"wrong password", h, "correct horse battery!", false},
		{"salted: same password, different hash, both verify", h2, "correct horse battery", h != h2},
		{"malformed hash", "pbkdf2-sha256$x$y", "correct horse battery", false},
		{"other scheme", "bcrypt$1$aa$bb", "correct horse battery", false},
	}
	for _, tc := range tests {
		if got := CheckPassword(tc.stored, tc.password); got != tc.want {
			t.Errorf("%s: CheckPassword = %v, want %v", tc.name, got, tc.want)
		}
	}
	if CheckNoPassword("cortex-no-such-account") {
		t.Error("CheckNoPassword accepted a password")
	}
}
