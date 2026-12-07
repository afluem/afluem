package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/statuswriter"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// PublicDocs is where the docs are published, for an instance without
// AFLUEM_PUBLIC_URL.
const PublicDocs = "https://docs.afluem.com/docs"

// Compat serves the provider-compatible APIs under compat.Prefix: each
// provider's routes behind compatGuard, recorded in the request log as
// API key requests named provider.operation.
func Compat(d Deps, providers ...compat.Provider) http.Handler {
	srv, log := newServer(d)
	docs := PublicDocs
	if d.PublicURL != "" {
		docs = strings.TrimSuffix(d.PublicURL, "/") + "/docs"
	}
	fetch := d.CompatFetch
	if fetch == nil {
		fetch = webhooks.SafeClient(false)
	}
	cd := compat.Deps{
		Pool: d.Pool, Enqueuer: d.Enqueuer, Secrets: d.Secrets, Hostname: d.Hostname, DNS: srv.resolver(),
		Fetch: fetch, Docs: docs, Log: log,
	}
	byName := map[string]compat.Provider{}
	handlers := map[string]http.Handler{}
	for _, p := range providers {
		byName[p.Name()] = p
		handlers[p.Name()] = http.StripPrefix(compat.Prefix+p.Name(), p.Handler(cd))
	}
	return requestlog.Capture(d.Requests, requestlog.SourceAPIKey, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _, _ := compat.Split(r.URL.Path)
		p, ok := byName[name]
		if !ok {
			requestlog.NoteOf(r.Context()).Skip()
			WriteProblem(w, r, http.StatusNotFound, "", "no compatible API is named "+name+"; see "+docs+compat.CoveragePage)
			return
		}
		srv.compatGuard(log, p, handlers[name]).ServeHTTP(w, r)
	}))
}

// compatGuard is guard for a compatible API: it caps the body, refuses an
// address that has used up refusedLimit, and authenticates the API key in
// p's auth slot before the body is read. A missing or unknown key costs a
// token of refusedLimit whatever status p answers it with, and so does
// every 429.
func (s Server) compatGuard(log *slog.Logger, p compat.Provider, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		note := requestlog.NoteOf(ctx)
		note.SetOperation(p.Name())
		ip := clientip.Key(r)
		limit := int64(BodyLimit)
		if p.Sends(r) {
			limit = SendBodyLimit
			note.MarkSend()
		}
		if r.ContentLength > limit {
			w.Header().Set("Connection", "close")
			p.WriteError(w, r, compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: tooLarge(limit)})
			return
		}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if wait := s.limits.refused.Wait(ip); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(seconds(wait)))
			p.WriteError(w, r, compat.Error{Status: http.StatusTooManyRequests, Code: compat.CodeRateLimited, RetryAfter: seconds(wait),
				Detail: "too many refused requests from this address, such as wrong API keys; try again in " + strconv.Itoa(seconds(wait)) + " seconds"})
			return
		}
		header, present := p.Credential(r)
		if !present {
			s.limits.refused.Take(ip)
			p.WriteError(w, r, compat.Error{Status: http.StatusUnauthorized, Code: compat.CodeMissingKey, Detail: "send an Afluem API key where the " + p.Name() + " API takes its key"})
			return
		}
		key, err := apikeys.Verify(ctx, s.pool, header, time.Now())
		if errors.Is(err, apikeys.ErrUnauthorized) {
			s.limits.refused.Take(ip)
			p.WriteError(w, r, compat.Error{Status: http.StatusUnauthorized, Code: compat.CodeInvalidKey, Detail: "the API key is not an active Afluem API key"})
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			p.WriteError(w, r, compat.Error{Status: http.StatusInternalServerError})
			return
		}
		note.SetActor(requestlog.Actor{Type: requestlog.ActorAPIKey, ID: key.ID.String(), Name: key.Name})
		caller := compat.Caller{Key: key}
		if key.Permission == apikeys.FullAccess && key.CreatedBy.Valid {
			user, err := store.New(s.pool).GetUser(ctx, key.CreatedBy)
			switch {
			case err == nil:
				caller.User = &user
			case !errors.Is(err, pgx.ErrNoRows):
				log.ErrorContext(ctx, "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
				p.WriteError(w, r, compat.Error{Status: http.StatusInternalServerError})
				return
			}
		}
		sw := &statuswriter.Writer{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(compat.WithCaller(ctx, caller)))
		if sw.Status() == http.StatusTooManyRequests {
			s.limits.refused.Take(ip)
		}
	})
}
