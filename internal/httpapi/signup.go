package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
)

const (
	codeLifetime = 15 * time.Minute
	codeResend   = time.Minute
	codeAttempts = 5
)

var codePattern = regexp.MustCompile(`^[0-9]{6}$`)

const wrongCode = "the code is wrong or has expired; ask for a new one"

// codeBlocker says why the instance cannot send a sign-up code now, or
// returns "" and the sender when it can.
func (s Server) codeBlocker(ctx context.Context, q *store.Queries) (sender, blocker string, err error) {
	sender, err = q.GetSignupSender(ctx)
	if err != nil {
		return "", "", err
	}
	if s.instance.Enqueuer == nil {
		return sender, "set AFLUEM_SECRET_KEY: the instance signs the code with the sender domain's DKIM key", nil
	}
	if sender == "" {
		return sender, "choose the address the codes come from", nil
	}
	_, domain, _ := strings.Cut(sender, "@")
	if _, err := q.DomainForSending(ctx, mta.Parents(domain)); errors.Is(err, pgx.ErrNoRows) {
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

// signupOpen reports whether people of an allowed domain may sign up now.
func (s Server) signupOpen(ctx context.Context, q *store.Queries) (bool, error) {
	names, err := q.ListSignupDomains(ctx)
	if err != nil || len(names) == 0 {
		return false, err
	}
	_, blocker, err := s.codeBlocker(ctx, q)
	return blocker == "", err
}

// signUpMember emails a sign-up code to an address of an allowed domain.
func (s Server) signUpMember(ctx context.Context, email, name, password string) (SignUpResponseObject, error) {
	q := store.New(s.pool)
	_, domain, _ := strings.Cut(email, "@")
	allowed, err := q.SignupDomainAllowed(ctx, domain)
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	if !allowed {
		return nil, problem{http.StatusForbidden, "sign up is closed to " + domain + "; ask the admin of this instance to allow the domain"}
	}
	sender, blocker, err := s.codeBlocker(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	if blocker != "" {
		return nil, problem{http.StatusForbidden, "sign up is closed: this instance cannot send the confirmation code yet"}
	}
	hash, err := auth.Hash(ctx, password)
	if errors.Is(err, auth.ErrPassword) {
		return nil, badRequest(err.Error()[len("auth: "):])
	}
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	now := time.Now()
	pending := SignUp202JSONResponse{Email: email, ExpiresAt: now.Add(codeLifetime).UTC()}
	if _, err := q.GetUserByEmail(ctx, email); err == nil {
		return pending, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	code, codeHash, err := auth.NewCode(email)
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	_, err = q.UpsertSignupCode(ctx, store.UpsertSignupCodeParams{
		Email: email, Name: name, PasswordHash: hash, CodeHash: codeHash,
		At: ts(now), ExpiresAt: ts(now.Add(codeLifetime)), ResendAfter: ts(now.Add(-codeResend)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pending, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	raw := s.codeMessage(sender, email, code, now)
	if _, err := s.instance.Enqueuer.Enqueue(ctx, mta.Message{Raw: raw, To: []string{email}, Origin: mta.Origin{Type: string(SourceTypeAccount), ID: "signup"}}); err != nil {
		if derr := q.DeleteSignupCode(context.WithoutCancel(ctx), email); derr != nil {
			err = errors.Join(err, derr)
		}
		return nil, fmt.Errorf("sign up: send the code: %w", err)
	}
	if err := q.DeleteExpiredSignupCodes(ctx, ts(now)); err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	return pending, nil
}

// codeMessage is the email that carries a sign-up code.
func (s Server) codeMessage(sender, to, code string, now time.Time) []byte {
	_, domain, _ := strings.Cut(sender, "@")
	where := "this afluem instance"
	if s.instance.PublicURL != "" {
		where = "afluem at " + s.instance.PublicURL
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

// VerifySignUp exchanges a sign-up code for a member account and a session.
func (s Server) VerifySignUp(ctx context.Context, req VerifySignUpRequestObject) (VerifySignUpResponseObject, error) {
	b := req.Body
	if b == nil || !codePattern.MatchString(b.Code) {
		return nil, badRequest("the code is 6 digits")
	}
	email := strings.ToLower(strings.TrimSpace(b.Email))
	now := time.Now()
	var user store.User
	var refusal error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetSignupCode(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			refusal = badRequest(wrongCode)
			return nil
		}
		if err != nil {
			return err
		}
		if !row.ExpiresAt.Time.After(now) {
			refusal = badRequest(wrongCode)
			return q.DeleteSignupCode(ctx, email)
		}
		if subtle.ConstantTimeCompare(row.CodeHash, auth.CodeHash(email, b.Code)) != 1 {
			refusal = badRequest(wrongCode)
			if row.Attempts+1 >= codeAttempts {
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
			refusal = problem{http.StatusForbidden, "sign up is closed to " + domain}
			return nil
		}
		hash := row.PasswordHash
		user, err = q.InsertMember(ctx, store.InsertMemberParams{Email: email, Name: row.Name, PasswordHash: &hash, At: ts(now)})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			refusal = conflict("this email already has an account; log in")
			return nil
		}
		if err != nil {
			return err
		}
		return s.startSession(ctx, q, user, now)
	})
	if err != nil {
		return nil, fmt.Errorf("verify sign up: %w", err)
	}
	if refusal != nil {
		return nil, refusal
	}
	return VerifySignUp201JSONResponse(userOf(user)), nil
}

func (s Server) signUpSettings(ctx context.Context, q *store.Queries) (SignUpSettings, error) {
	names, err := q.ListSignupDomains(ctx)
	if err != nil {
		return SignUpSettings{}, err
	}
	sender, blocker, err := s.codeBlocker(ctx, q)
	if err != nil {
		return SignUpSettings{}, err
	}
	out := SignUpSettings{AllowedDomains: names, CanSend: blocker == ""}
	if out.AllowedDomains == nil {
		out.AllowedDomains = []string{}
	}
	if sender != "" {
		out.Sender = &sender
	}
	if blocker != "" {
		out.Blocker = &blocker
	}
	return out, nil
}

// GetSignUpSettings answers who may sign up and whether codes can go out.
func (s Server) GetSignUpSettings(ctx context.Context, _ GetSignUpSettingsRequestObject) (GetSignUpSettingsResponseObject, error) {
	out, err := s.signUpSettings(ctx, store.New(s.pool))
	if err != nil {
		return nil, fmt.Errorf("sign-up settings: %w", err)
	}
	return GetSignUpSettings200JSONResponse(out), nil
}

// UpdateSignUpSettings replaces the allowed domains and the sender; admin only.
func (s Server) UpdateSignUpSettings(ctx context.Context, req UpdateSignUpSettingsRequestObject) (UpdateSignUpSettingsResponseObject, error) {
	if user, _ := ctx.Value(userContext{}).(store.User); user.Role != string(UserRoleAdmin) {
		return nil, problem{http.StatusForbidden, "only the admin may change who signs up"}
	}
	b := req.Body
	if b == nil || len(b.AllowedDomains) > 100 {
		return nil, badRequest("allowed_domains takes at most 100 domains")
	}
	names := make([]string, 0, len(b.AllowedDomains))
	for _, d := range b.AllowedDomains {
		n, err := domains.Normalize(d)
		if err != nil {
			return nil, badRequest(d + " is not a domain name, such as example.com")
		}
		names = append(names, n)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	sender := ""
	if strings.TrimSpace(b.Sender) != "" {
		a, err := mail.ParseAddress(strings.TrimSpace(b.Sender))
		if err != nil || a.Name != "" || !strings.Contains(a.Address, "@") {
			return nil, badRequest("sender must be an address, such as accounts@example.com")
		}
		local, domain, _ := strings.Cut(a.Address, "@")
		sender = local + "@" + strings.ToLower(domain)
	}
	now := time.Now()
	var out SignUpSettings
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if sender != "" {
			_, domain, _ := strings.Cut(sender, "@")
			if _, err := q.DomainForSending(ctx, mta.Parents(domain)); errors.Is(err, pgx.ErrNoRows) {
				return unprocessable("the sender's domain " + domain + " is not a sending domain; add it on Domains")
			} else if err != nil {
				return err
			}
		}
		if err := q.ReplaceSignupDomains(ctx, store.ReplaceSignupDomainsParams{Names: names, At: ts(now)}); err != nil {
			return err
		}
		if err := q.SetSignupSender(ctx, store.SetSignupSenderParams{Sender: sender, At: ts(now)}); err != nil {
			return err
		}
		var err error
		out, err = s.signUpSettings(ctx, q)
		return err
	})
	var p problem
	if errors.As(err, &p) {
		return nil, p
	}
	if err != nil {
		return nil, fmt.Errorf("sign-up settings: %w", err)
	}
	return UpdateSignUpSettings200JSONResponse(out), nil
}
