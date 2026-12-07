package resend

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/compat"
)

type apiKeyObject struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
}

func (h handler) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "listApiKeys", false) {
		return
	}
	p, ok := h.pageOf(w, r)
	if !ok {
		return
	}
	keys, err := apikeys.List(r.Context(), h.Pool)
	if err != nil {
		h.Fail(w, r, err)
		return
	}
	var active []apiKeyObject
	for _, k := range keys {
		if k.RevokedAt.Valid {
			continue
		}
		o := apiKeyObject{ID: k.ID.String(), Name: k.Name, CreatedAt: k.CreatedAt.Time.UTC().Format(time.RFC3339Nano)}
		if k.LastUsedAt.Valid {
			o.LastUsedAt = new(k.LastUsedAt.Time.UTC().Format(time.RFC3339Nano))
		}
		active = append(active, o)
	}
	ids := make([]string, len(active))
	for i, k := range active {
		ids[i] = k.ID
	}
	start, end, more := p.cut(ids)
	data := append([]apiKeyObject{}, active[start:end]...)
	compat.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "has_more": more, "data": data})
}

// apiKeyCreate is Resend's POST /api-keys body. A key limited to one
// domain has no Afluem counterpart, so domain_id answers 501.
type apiKeyCreate struct {
	Name       string  `json:"name"`
	Permission string  `json:"permission"`
	DomainID   *string `json:"domain_id"`
}

func (h handler) createAPIKey(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "createApiKey", false) {
		return
	}
	var b apiKeyCreate
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		h.Fail(w, r, invalid("the body must be a JSON object with a name"))
		return
	}
	if b.DomainID != nil {
		h.Fail(w, r, compat.NotImplemented(Name, h.Docs, "domain_id (an Afluem key sends from every domain)"))
		return
	}
	caller, _ := compat.CallerOf(r.Context())
	k, key, err := apikeys.Create(r.Context(), h.Pool, apikeys.New{Name: b.Name, Owner: caller.User.ID, Permission: b.Permission}, time.Now())
	switch {
	case errors.Is(err, apikeys.ErrName):
		h.Fail(w, r, invalid("name must be 1 to 64 characters"))
		return
	case errors.Is(err, apikeys.ErrPermission):
		h.Fail(w, r, invalid("permission must be sending_access or full_access"))
		return
	case err != nil:
		h.Fail(w, r, err)
		return
	}
	compat.WriteJSON(w, http.StatusOK, map[string]string{"id": k.ID.String(), "token": key})
}

func (h handler) removeAPIKey(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "removeApiKey", false) {
		return
	}
	id := r.PathValue("id")
	caller, _ := compat.CallerOf(r.Context())
	err := apikeys.Revoke(r.Context(), h.Pool, id, *caller.User, time.Now())
	switch {
	case errors.Is(err, apikeys.ErrNotFound):
		h.Fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "no API key " + id})
	case errors.Is(err, apikeys.ErrNotOwner):
		h.Fail(w, r, compat.Error{Status: http.StatusForbidden, Code: compat.CodeAdminRequired, Detail: "only the person who created the key or an admin may revoke it"})
	case err != nil:
		h.Fail(w, r, err)
	default:
		compat.WriteJSON(w, http.StatusOK, map[string]any{"object": "api_key", "id": id, "deleted": true})
	}
}
