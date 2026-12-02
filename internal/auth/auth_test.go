package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := Hash(t.Context(), "correct horse battery")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("%q %v", h, err)
	}
	other, _ := Hash(t.Context(), "correct horse battery")
	if other == h {
		t.Fatal("two hashes of one password share a salt")
	}
	for _, c := range []struct {
		password, encoded string
		want              bool
	}{
		{"correct horse battery", h, true},
		{"correct horse batterz", h, false},
		{"correct horse battery", "", false},
	} {
		ok, err := Verify(t.Context(), c.password, c.encoded)
		if err != nil || ok != c.want {
			t.Errorf("%q against %q: %v %v", c.password, c.encoded, ok, err)
		}
	}
	if _, err := Verify(t.Context(), "x", "$2a$10$bcrypt"); err == nil {
		t.Error("a bcrypt hash verified")
	}
	for _, p := range []string{"short", strings.Repeat("x", 257)} {
		if _, err := Hash(t.Context(), p); !errors.Is(err, ErrPassword) {
			t.Errorf("%d characters: %v", len(p), err)
		}
	}
}

func TestTokens(t *testing.T) {
	a, ha, _ := NewToken()
	b, _, _ := NewToken()
	if a == b || len(a) != 43 || string(ha) != string(TokenHash(a)) {
		t.Fatalf("%q %q", a, b)
	}
}
