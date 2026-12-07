// Package auth hashes passwords with Argon2id and issues the session
// tokens of the console. A token is 32 random bytes; the database keeps
// only its SHA-256.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/afluem/afluem/internal/store"
)

const (
	CookieName  = "afluem_session"
	IdleTimeout = 7 * 24 * time.Hour
	MaxAge      = 30 * 24 * time.Hour
	MinPassword = 12
	MaxPassword = 256
	// UnusedClient is how long an OAuth client that nobody authorized
	// stays registered: retention deletes it after, and registration
	// counts only the younger ones against its limit.
	UnusedClient = 24 * time.Hour

	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
)

var (
	ErrPassword = fmt.Errorf("auth: a password must be %d to %d characters", MinPassword, MaxPassword)
	errFormat   = errors.New("auth: the stored hash is not argon2id")
)

var hashing = make(chan struct{}, 4)

// Hash returns the PHC string of password under Argon2id. At most four
// hashes run at once, so a burst of logins cannot take 64 MiB each
// without bound.
func Hash(ctx context.Context, password string) (string, error) {
	if n := len([]rune(password)); n < MinPassword || n > MaxPassword {
		return "", ErrPassword
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := derive(ctx, password, salt, argonTime, argonMemory, argonThreads)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify reports whether password matches the PHC string encoded. An
// empty encoded is checked against a fixed hash, so an unknown user
// costs as much time as a known one.
func Verify(ctx context.Context, password, encoded string) (bool, error) {
	if encoded == "" {
		encoded = decoy
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errFormat
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, errFormat
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, errFormat
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, errFormat
	}
	got, err := derive(ctx, password, salt, t, m, p)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1 && encoded != decoy, nil
}

const decoy = "$argon2id$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func derive(ctx context.Context, password string, salt []byte, t, m uint32, p uint8) ([]byte, error) {
	select {
	case hashing <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, t, m, p, argonKeyLen), nil
}

// NewToken returns a session token and the hash the database keeps.
func NewToken() (string, []byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, TokenHash(token), nil
}

// TokenHash is what the database keeps of a token.
func TokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// NewCode returns a 6-digit sign-up code for email and the hash the
// database keeps.
func NewCode(email string) (string, []byte, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", nil, err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	return code, CodeHash(email, code), nil
}

// CodeHash is what the database keeps of the sign-up code of email.
func CodeHash(email, code string) []byte {
	h := sha256.Sum256([]byte(email + "\x00" + code))
	return h[:]
}

// RoleAdmin is the role of a person who may change the instance; any
// other user is a member.
const RoleAdmin = "admin"

// Admin reports whether u is an admin.
func Admin(u store.User) bool { return u.Role == RoleAdmin }
