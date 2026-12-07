package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

var (
	// ErrSignedOut means the token names no session in force.
	ErrSignedOut = errors.New("auth: no session in force")
	// ErrHasAdmin means the first admin exists, so setup is over.
	ErrHasAdmin = errors.New("auth: the instance already has an admin")
	// ErrWrongPassword means no user has the email or the password differs.
	ErrWrongPassword = errors.New("auth: the email or the password is wrong")
	// ErrDomainNotAllowed means people of the email's domain may not sign up.
	ErrDomainNotAllowed = errors.New("auth: sign up is closed to the email's domain")
	// ErrAccountExists means the email already has an account.
	ErrAccountExists = errors.New("auth: the email already has an account")
)

// setupLock serializes the creation of the first admin.
const setupLock = 7012

// SessionUser answers the user of the session token, and records that the
// session was used at now. A session ends MaxAge after it started or
// IdleTimeout after its last use.
func SessionUser(ctx context.Context, db store.DBTX, token string, now time.Time) (store.User, error) {
	if token == "" {
		return store.User{}, ErrSignedOut
	}
	q := store.New(db)
	row, err := q.GetSessionUser(ctx, TokenHash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, ErrSignedOut
	}
	if err != nil {
		return store.User{}, fmt.Errorf("auth: session: %w", err)
	}
	if !row.ExpiresAt.Time.After(now) || row.LastSeenAt.Time.Add(IdleTimeout).Before(now) {
		return store.User{}, ErrSignedOut
	}
	if err := q.TouchSession(ctx, store.TouchSessionParams{TokenHash: row.TokenHash, At: store.Time(now)}); err != nil {
		return store.User{}, fmt.Errorf("auth: session: %w", err)
	}
	return row.User, nil
}

// startSession stores a new session of user and returns its token.
func startSession(ctx context.Context, q *store.Queries, user pgtype.UUID, now time.Time) (string, error) {
	token, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := q.InsertSession(ctx, store.InsertSessionParams{TokenHash: hash, UserID: user, At: store.Time(now), ExpiresAt: store.Time(now.Add(MaxAge))}); err != nil {
		return "", fmt.Errorf("auth: start session: %w", err)
	}
	return token, nil
}

// EndSession deletes the session of token.
func EndSession(ctx context.Context, db store.DBTX, token string) error {
	if err := store.New(db).DeleteSession(ctx, TokenHash(token)); err != nil {
		return fmt.Errorf("auth: end session: %w", err)
	}
	return nil
}

// SetupRequired reports whether the instance has no user yet, so the
// next sign up creates the first admin.
func SetupRequired(ctx context.Context, db store.DBTX) (bool, error) {
	n, err := store.New(db).CountUsers(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: count users: %w", err)
	}
	return n == 0, nil
}

// CreateFirstAdmin creates the first admin with a password and starts
// their session; once a user exists it is ErrHasAdmin.
func CreateFirstAdmin(ctx context.Context, pool *pgxpool.Pool, email, name, password string, now time.Time) (store.User, string, error) {
	hash, err := Hash(ctx, password)
	if err != nil {
		return store.User{}, "", err
	}
	var (
		user  store.User
		token string
	)
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, setupLock); err != nil {
			return err
		}
		q := store.New(tx)
		user, err = q.InsertFirstAdmin(ctx, store.InsertFirstAdminParams{Email: email, Name: name, PasswordHash: &hash, At: store.Time(now)})
		if err != nil {
			return err
		}
		token, err = startSession(ctx, q, user.ID, now)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, "", ErrHasAdmin
	}
	if err != nil {
		return store.User{}, "", fmt.Errorf("auth: first admin: %w", err)
	}
	return user, token, nil
}

// LogIn checks the email and password and starts a session. It verifies
// a password even for an unknown email, so the time taken does not tell
// which emails have an account.
func LogIn(ctx context.Context, db store.DBTX, email, password string, now time.Time) (store.User, string, error) {
	q := store.New(db)
	user, err := q.GetUserByEmail(ctx, email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, "", fmt.Errorf("auth: log in: %w", err)
	}
	found := err == nil
	ok, err := Verify(ctx, password, store.Deref(user.PasswordHash))
	if err != nil {
		return store.User{}, "", fmt.Errorf("auth: log in: %w", err)
	}
	if !found || !ok {
		return store.User{}, "", ErrWrongPassword
	}
	token, err := startSession(ctx, q, user.ID, now)
	if err != nil {
		return store.User{}, "", err
	}
	return user, token, nil
}

// SignInIdentity starts a session for the user linked to the account
// subject of provider, or for the user with its verified email, linking
// it; otherwise it creates the first admin, or a member when sign up is
// open to the email's domain (else ErrDomainNotAllowed).
func SignInIdentity(ctx context.Context, pool *pgxpool.Pool, provider, subject, email, name string, now time.Time) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var token string
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		user, err := q.GetIdentityUser(ctx, store.GetIdentityUserParams{Provider: provider, Subject: subject})
		if err == nil {
			token, err = startSession(ctx, q, user.ID, now)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		user, err = q.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			user, err = createFromIdentity(ctx, tx, q, email, name, now)
		}
		if err != nil {
			return err
		}
		if err := q.InsertIdentity(ctx, store.InsertIdentityParams{Provider: provider, Subject: subject, UserID: user.ID, Email: email, At: store.Time(now)}); err != nil {
			return err
		}
		token, err = startSession(ctx, q, user.ID, now)
		return err
	})
	return token, err
}

func createFromIdentity(ctx context.Context, tx pgx.Tx, q *store.Queries, email, name string, now time.Time) (store.User, error) {
	local, domain, _ := strings.Cut(email, "@")
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		name = local
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, setupLock); err != nil {
		return store.User{}, err
	}
	user, err := q.InsertFirstAdmin(ctx, store.InsertFirstAdminParams{Email: email, Name: name, At: store.Time(now)})
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return user, err
	}
	allowed, err := q.SignupDomainAllowed(ctx, domain)
	if err != nil {
		return store.User{}, err
	}
	if !allowed {
		return store.User{}, ErrDomainNotAllowed
	}
	user, err = q.InsertMember(ctx, store.InsertMemberParams{Email: email, Name: name, At: store.Time(now)})
	if unique(err) {
		return store.User{}, errors.New("auth: the email signed up at the same time")
	}
	return user, err
}

func unique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
