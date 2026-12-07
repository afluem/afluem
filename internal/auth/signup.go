package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/store"
)

const (
	// CodeLifetime is how long a sign-up code works.
	CodeLifetime = 15 * time.Minute
	codeResend   = time.Minute
	// CodeAttempts is how many wrong codes delete a sign-up code.
	CodeAttempts = 5
)

var (
	// ErrCannotSend means the instance cannot send a sign-up code now.
	ErrCannotSend = errors.New("auth: the instance cannot send the sign-up code yet")
	// ErrWrongCode means the code is unknown, wrong or expired.
	ErrWrongCode = errors.New("auth: the code is wrong or has expired")
	// ErrSenderDomain means the sender's domain is not a sending domain.
	ErrSenderDomain = errors.New("auth: the sender's domain is not a sending domain")
)

// SignUp lets people of the allowed domains create a member account
// with a code the instance emails them.
type SignUp struct {
	Pool *pgxpool.Pool
	// Enqueuer sends the codes; nil means the instance cannot sign them.
	Enqueuer *queue.Enqueuer
	// PublicURL names the instance in the code's email.
	PublicURL string
}

// SignUpSettings are the allowed domains, the address codes come from,
// and why codes cannot go out ("" when they can).
type SignUpSettings struct {
	AllowedDomains []string
	Sender         string
	Blocker        string
}

// blocker says why the instance cannot send a sign-up code now, or
// returns "" and the sender when it can.
func (s SignUp) blocker(ctx context.Context, q *store.Queries) (sender, blocker string, err error) {
	sender, err = q.GetSignupSender(ctx)
	if err != nil {
		return "", "", err
	}
	if s.Enqueuer == nil {
		return sender, "set AFLUEM_SECRET_KEY: the instance signs the code with the sender domain's DKIM key", nil
	}
	if sender == "" {
		return sender, "choose the address the codes come from", nil
	}
	_, domain, _ := strings.Cut(sender, "@")
	if _, err := q.DomainForSending(ctx, queue.Parents(domain)); errors.Is(err, pgx.ErrNoRows) {
		return sender, "the sender's domain " + domain + " is not a sending domain; add it on Domains", nil
	} else if err != nil {
		return "", "", err
	}
	pool, err := q.GetDefaultIPPool(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return sender, "the instance has no default IP pool", nil
	}
	if err != nil {
		return "", "", err
	}
	ips, err := q.ListSendingIPs(ctx, pool.ID)
	if err != nil {
		return "", "", err
	}
	if len(ips) == 0 {
		return sender, "the default IP pool has no address ready to send", nil
	}
	return sender, "", nil
}

// Open reports whether people of an allowed domain may sign up now.
func (s SignUp) Open(ctx context.Context) (bool, error) {
	q := store.New(s.Pool)
	names, err := q.ListSignupDomains(ctx)
	if err != nil || len(names) == 0 {
		return false, err
	}
	_, blocker, err := s.blocker(ctx, q)
	return blocker == "", err
}

func (s SignUp) settings(ctx context.Context, q *store.Queries) (SignUpSettings, error) {
	names, err := q.ListSignupDomains(ctx)
	if err != nil {
		return SignUpSettings{}, fmt.Errorf("auth: sign-up settings: %w", err)
	}
	sender, blocker, err := s.blocker(ctx, q)
	if err != nil {
		return SignUpSettings{}, fmt.Errorf("auth: sign-up settings: %w", err)
	}
	if names == nil {
		names = []string{}
	}
	return SignUpSettings{AllowedDomains: names, Sender: sender, Blocker: blocker}, nil
}

// Settings answers who may sign up and whether codes can go out.
func (s SignUp) Settings(ctx context.Context) (SignUpSettings, error) {
	return s.settings(ctx, store.New(s.Pool))
}

// Update replaces the allowed domains and the sender ("" for none); a
// sender must be of a sending domain (ErrSenderDomain).
func (s SignUp) Update(ctx context.Context, domains []string, sender string, now time.Time) (SignUpSettings, error) {
	var out SignUpSettings
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if sender != "" {
			_, domain, _ := strings.Cut(sender, "@")
			if _, err := q.DomainForSending(ctx, queue.Parents(domain)); errors.Is(err, pgx.ErrNoRows) {
				return ErrSenderDomain
			} else if err != nil {
				return err
			}
		}
		if err := q.ReplaceSignupDomains(ctx, store.ReplaceSignupDomainsParams{Names: domains, At: store.Time(now)}); err != nil {
			return err
		}
		if err := q.SetSignupSender(ctx, store.SetSignupSenderParams{Sender: sender, At: store.Time(now)}); err != nil {
			return err
		}
		var err error
		out, err = s.settings(ctx, q)
		return err
	})
	if err != nil && !errors.Is(err, ErrSenderDomain) {
		return SignUpSettings{}, fmt.Errorf("auth: sign-up settings: %w", err)
	}
	return out, err
}

// Request emails a sign-up code to email, of an allowed domain, and
// answers when it expires. An email that has an account, or that got a
// code less than a minute ago, gets no new code and the same answer.
func (s SignUp) Request(ctx context.Context, email, name, password string, now time.Time) (time.Time, error) {
	q := store.New(s.Pool)
	_, domain, _ := strings.Cut(email, "@")
	allowed, err := q.SignupDomainAllowed(ctx, domain)
	if err != nil {
		return time.Time{}, fmt.Errorf("auth: sign up: %w", err)
	}
	if !allowed {
		return time.Time{}, ErrDomainNotAllowed
	}
	sender, blocker, err := s.blocker(ctx, q)
	if err != nil {
		return time.Time{}, fmt.Errorf("auth: sign up: %w", err)
	}
	if blocker != "" {
		return time.Time{}, ErrCannotSend
	}
	hash, err := Hash(ctx, password)
	if err != nil {
		return time.Time{}, err
	}
	expires := now.Add(CodeLifetime).UTC()
	if _, err := q.GetUserByEmail(ctx, email); err == nil {
		return expires, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, fmt.Errorf("auth: sign up: %w", err)
	}
	code, codeHash, err := NewCode(email)
	if err != nil {
		return time.Time{}, fmt.Errorf("auth: sign up: %w", err)
	}
	_, err = q.UpsertSignupCode(ctx, store.UpsertSignupCodeParams{
		Email: email, Name: name, PasswordHash: hash, CodeHash: codeHash,
		At: store.Time(now), ExpiresAt: store.Time(now.Add(CodeLifetime)), ResendAfter: store.Time(now.Add(-codeResend)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return expires, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("auth: sign up: %w", err)
	}
	raw := s.codeMessage(sender, email, code, now)
	if _, err := s.Enqueuer.Enqueue(ctx, queue.Message{Raw: raw, To: []string{email}, Origin: queue.Origin{Type: queue.AccountOrigin, ID: "signup"}}); err != nil {
		if derr := q.DeleteSignupCode(context.WithoutCancel(ctx), email); derr != nil {
			err = errors.Join(err, derr)
		}
		return time.Time{}, fmt.Errorf("auth: sign up: send the code: %w", err)
	}
	return expires, nil
}

// codeMessage is the email that carries a sign-up code.
func (s SignUp) codeMessage(sender, to, code string, now time.Time) []byte {
	_, domain, _ := strings.Cut(sender, "@")
	where := "this afluem instance"
	if s.PublicURL != "" {
		where = "afluem at " + s.PublicURL
	}
	lines := []string{
		"From: " + (&mail.Address{Name: "afluem", Address: sender}).String(),
		"To: " + to,
		"Subject: Your afluem sign-up code",
		"Date: " + now.UTC().Format(time.RFC1123Z),
		"Message-ID: <" + uuid.NewString() + "@" + domain + ">",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: 7bit",
		"",
		"Your code to finish signing up to " + where + ":",
		"",
		code,
		"",
		"It expires in 15 minutes. If you did not sign up, ignore this email.",
		"",
	}
	return []byte(strings.Join(lines, "\r\n"))
}

// Verify exchanges the sign-up code of email for a member account and a
// session. A wrong code counts as an attempt; the fifth, or an expired
// code, deletes it.
func (s SignUp) Verify(ctx context.Context, email, code string, now time.Time) (store.User, string, error) {
	var (
		user    store.User
		token   string
		refusal error
	)
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetSignupCode(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			refusal = ErrWrongCode
			return nil
		}
		if err != nil {
			return err
		}
		if !row.ExpiresAt.Time.After(now) {
			refusal = ErrWrongCode
			return q.DeleteSignupCode(ctx, email)
		}
		if subtle.ConstantTimeCompare(row.CodeHash, CodeHash(email, code)) != 1 {
			refusal = ErrWrongCode
			if row.Attempts+1 >= CodeAttempts {
				return q.DeleteSignupCode(ctx, email)
			}
			return q.RecordSignupCodeAttempt(ctx, email)
		}
		if err := q.DeleteSignupCode(ctx, email); err != nil {
			return err
		}
		_, domain, _ := strings.Cut(email, "@")
		allowed, err := q.SignupDomainAllowed(ctx, domain)
		if err != nil {
			return err
		}
		if !allowed {
			refusal = ErrDomainNotAllowed
			return nil
		}
		hash := row.PasswordHash
		user, err = q.InsertMember(ctx, store.InsertMemberParams{Email: email, Name: row.Name, PasswordHash: &hash, At: store.Time(now)})
		if unique(err) {
			refusal = ErrAccountExists
			return nil
		}
		if err != nil {
			return err
		}
		token, err = startSession(ctx, q, user.ID, now)
		return err
	})
	if err != nil {
		return store.User{}, "", fmt.Errorf("auth: verify sign up: %w", err)
	}
	if refusal != nil {
		return store.User{}, "", refusal
	}
	return user, token, nil
}
