package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/domains"
)

var codePattern = regexp.MustCompile(`^[0-9]{6}$`)

const wrongCode = "the code is wrong or has expired; ask for a new one"

// signUpError answers an error of asking for a sign-up code for email.
func signUpError(email string, err error) error {
	_, domain, _ := strings.Cut(email, "@")
	switch {
	case errors.Is(err, auth.ErrDomainNotAllowed):
		return problem{http.StatusForbidden, codeSignUpClosed, "sign up is closed to " + domain + "; ask the admin of this instance to allow the domain"}
	case errors.Is(err, auth.ErrCannotSend):
		return problem{http.StatusForbidden, codeSignUpClosed, "sign up is closed: this instance cannot send the confirmation code yet"}
	}
	return passwordError(err)
}

// VerifySignUp exchanges a sign-up code for a member account and a session.
func (s Server) VerifySignUp(ctx context.Context, req VerifySignUpRequestObject) (VerifySignUpResponseObject, error) {
	b := req.Body
	if b == nil || !codePattern.MatchString(b.Code) {
		return nil, badRequest("the code is 6 digits")
	}
	email := strings.ToLower(strings.TrimSpace(b.Email))
	user, token, err := s.signUp().Verify(ctx, email, b.Code, time.Now())
	_, domain, _ := strings.Cut(email, "@")
	switch {
	case errors.Is(err, auth.ErrWrongCode):
		return nil, badRequest(wrongCode)
	case errors.Is(err, auth.ErrDomainNotAllowed):
		return nil, problem{http.StatusForbidden, codeSignUpClosed, "sign up is closed to " + domain}
	case errors.Is(err, auth.ErrAccountExists):
		return nil, conflict("this email already has an account; log in")
	case err != nil:
		return nil, err
	}
	s.setSession(ctx, token)
	return VerifySignUp201JSONResponse(userOf(user)), nil
}

func signUpSettingsOf(in auth.SignUpSettings) SignUpSettings {
	out := SignUpSettings{AllowedDomains: in.AllowedDomains, CanSend: in.Blocker == ""}
	if in.Sender != "" {
		out.Sender = &in.Sender
	}
	if in.Blocker != "" {
		out.Blocker = &in.Blocker
	}
	return out
}

// GetSignUpSettings answers who may sign up and whether codes can go out.
func (s Server) GetSignUpSettings(ctx context.Context, _ GetSignUpSettingsRequestObject) (GetSignUpSettingsResponseObject, error) {
	out, err := s.signUp().Settings(ctx)
	if err != nil {
		return nil, err
	}
	return GetSignUpSettings200JSONResponse(signUpSettingsOf(out)), nil
}

// UpdateSignUpSettings replaces the allowed domains and the sender.
func (s Server) UpdateSignUpSettings(ctx context.Context, req UpdateSignUpSettingsRequestObject) (UpdateSignUpSettingsResponseObject, error) {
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
	out, err := s.signUp().Update(ctx, names, sender, time.Now())
	if errors.Is(err, auth.ErrSenderDomain) {
		_, domain, _ := strings.Cut(sender, "@")
		return nil, unprocessable("the sender's domain " + domain + " is not a sending domain; add it on Domains")
	}
	if err != nil {
		return nil, err
	}
	return UpdateSignUpSettings200JSONResponse(signUpSettingsOf(out)), nil
}
