package resend

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
)

// record is one DNS record of Resend's domain object.
type record struct {
	Record string `json:"record"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	TTL    string `json:"ttl"`
	Status string `json:"status"`
	Value  string `json:"value"`
}

// domainObject is Resend's domain object, with records on a single
// domain.
type domainObject struct {
	Object            string            `json:"object,omitempty"`
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Status            string            `json:"status"`
	CreatedAt         string            `json:"created_at"`
	Capabilities      map[string]string `json:"capabilities"`
	OpenTracking      bool              `json:"open_tracking"`
	ClickTracking     bool              `json:"click_tracking"`
	TrackingSubdomain string            `json:"tracking_subdomain"`
	Records           []record          `json:"records,omitempty"`
}

// recordNames are Resend's labels of Afluem's record kinds; a kind Resend
// has no label for keeps a label of its own.
var recordNames = map[string]string{
	domains.KindSPF: "SPF", domains.KindDKIM: "DKIM", domains.KindDMARC: "DMARC", domains.KindReturnPath: "Return-Path",
	domains.KindTracking: "Tracking", domains.KindMTASTS: "MTA-STS", domains.KindMTASTSHost: "MTA-STS",
	domains.KindTLSRPT: "TLS-RPT", domains.KindDMARCReport: "DMARC-Report",
}

// domainStatus is Resend's status of a domain: a domain never checked has
// not started, and one whose required records pass but an optional one
// does not is partially verified.
func domainStatus(v domains.View) string {
	switch v.Status {
	case domains.StatusVerified:
		return "verified"
	case domains.StatusAttention:
		return "partially_verified"
	case domains.StatusFailing:
		return "failed"
	}
	if !v.CheckedAt.Valid {
		return "not_started"
	}
	return "pending"
}

func recordStatus(v domains.View, state string) string {
	switch state {
	case domains.Verified:
		return "verified"
	case domains.Pending:
		if !v.CheckedAt.Valid {
			return "not_started"
		}
		return "pending"
	}
	return "failed"
}

func domainOf(v domains.View, records bool) domainObject {
	out := domainObject{
		ID: v.ID.String(), Name: v.Name, Status: domainStatus(v), CreatedAt: v.CreatedAt.Time.UTC().Format(time.RFC3339Nano),
		Capabilities: map[string]string{"sending": "enabled", "receiving": "disabled"},
		OpenTracking: v.OpenTracking, ClickTracking: v.ClickTracking, TrackingSubdomain: v.TrackingSubdomain,
	}
	if records {
		out.Object = "domain"
		out.Records = []record{}
		for _, c := range v.Records {
			out.Records = append(out.Records, record{Record: recordNames[c.Kind], Name: c.Host, Type: c.Type, TTL: "Auto", Status: recordStatus(v, c.State), Value: c.Value})
		}
	}
	return out
}

func (h handler) domainError(w http.ResponseWriter, r *http.Request, id string, err error) {
	switch {
	case errors.Is(err, domains.ErrNotFound):
		h.Fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "no domain " + id})
	case errors.Is(err, domains.ErrSubdomain), errors.Is(err, domains.ErrName):
		h.Fail(w, r, invalid(strings.TrimPrefix(err.Error(), "domains: ")))
	case errors.Is(err, domains.ErrNoHostname), errors.Is(err, secrets.ErrNoKey):
		h.Fail(w, r, compat.Error{Status: http.StatusServiceUnavailable, Detail: strings.TrimPrefix(err.Error(), "domains: ")})
	default:
		h.Fail(w, r, err)
	}
}

// page is a Resend list page: limit, and after or before an id, over
// items in their list order.
type page struct {
	limit         int
	after, before string
}

// pageOf reads limit, after and before, answering 422 to bad ones.
func (h handler) pageOf(w http.ResponseWriter, r *http.Request) (page, bool) {
	q := r.URL.Query()
	p := page{limit: 20, after: q.Get("after"), before: q.Get("before")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			h.Fail(w, r, invalid("limit must be 1 to 100"))
			return p, false
		}
		p.limit = n
	}
	if p.after != "" && p.before != "" {
		h.Fail(w, r, invalid("send after or before, not both"))
		return p, false
	}
	return p, true
}

// cut answers the ids' page and whether more follow, as indexes into ids.
func (p page) cut(ids []string) (int, int, bool) {
	switch {
	case p.after != "":
		start := len(ids)
		for i, id := range ids {
			if id == p.after {
				start = i + 1
			}
		}
		end := min(start+p.limit, len(ids))
		return start, end, end < len(ids)
	case p.before != "":
		end := 0
		for i, id := range ids {
			if id == p.before {
				end = i
			}
		}
		start := max(end-p.limit, 0)
		return start, end, start > 0
	}
	end := min(p.limit, len(ids))
	return 0, end, end < len(ids)
}

func (h handler) listDomains(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "listDomains", false) {
		return
	}
	p, ok := h.pageOf(w, r)
	if !ok {
		return
	}
	views, err := domains.List(r.Context(), h.Pool, h.Hostname)
	if err != nil {
		h.Fail(w, r, err)
		return
	}
	ids := make([]string, len(views))
	for i, v := range views {
		ids[i] = v.ID.String()
	}
	start, end, more := p.cut(ids)
	data := make([]domainObject, 0, end-start)
	for _, v := range views[start:end] {
		data = append(data, domainOf(v, false))
	}
	compat.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "has_more": more, "data": data})
}

func (h handler) getDomain(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "getDomain", false) {
		return
	}
	id := r.PathValue("id")
	v, err := domains.Get(r.Context(), h.Pool, id, h.Hostname)
	if err != nil {
		h.domainError(w, r, id, err)
		return
	}
	compat.WriteJSON(w, http.StatusOK, domainOf(v, true))
}

// domainCreate is Resend's POST /domains body; region has no meaning on
// an instance and is ignored.
type domainCreate struct {
	Name              string          `json:"name"`
	Region            string          `json:"region"`
	CustomReturnPath  *string         `json:"custom_return_path"`
	Capabilities      json.RawMessage `json:"capabilities"`
	TLS               *string         `json:"tls"`
	OpenTracking      *bool           `json:"open_tracking"`
	ClickTracking     *bool           `json:"click_tracking"`
	TrackingSubdomain *string         `json:"tracking_subdomain"`
}

// unsupported names an option the instance does not take: a return path
// other than bounce, enforced TLS, or receiving.
func (b domainCreate) unsupported() string {
	switch {
	case b.CustomReturnPath != nil && *b.CustomReturnPath != "bounce":
		return "custom_return_path (the return path is bounce.<domain>)"
	case b.TLS != nil && *b.TLS == "enforced":
		return "tls enforced"
	case len(b.Capabilities) > 0 && strings.Contains(strings.ReplaceAll(string(b.Capabilities), " ", ""), `"receiving":"enabled"`):
		return "capabilities.receiving"
	}
	return ""
}

func (h handler) createDomain(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "createDomain", true) {
		return
	}
	var b domainCreate
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		h.Fail(w, r, invalid("the body must be a JSON domain"))
		return
	}
	if what := b.unsupported(); what != "" {
		h.Fail(w, r, compat.NotImplemented(Name, h.Docs, what))
		return
	}
	if strings.TrimSpace(b.Name) == "" {
		h.Fail(w, r, invalid("name is required"))
		return
	}
	d, err := domains.Add(r.Context(), h.Pool, h.Secrets, b.Name, h.Hostname)
	if errors.Is(err, domains.ErrExists) {
		h.Fail(w, r, invalid(strings.TrimSpace(b.Name)+" is already on this instance"))
		return
	}
	if err != nil {
		h.domainError(w, r, "", err)
		return
	}
	id := d.ID.String()
	var v domains.View
	if b.OpenTracking != nil || b.ClickTracking != nil || b.TrackingSubdomain != nil {
		v, err = domains.SetTracking(r.Context(), h.Pool, h.DNS, id, b.OpenTracking, b.ClickTracking, b.TrackingSubdomain, h.Hostname, time.Now().UTC())
	} else {
		v, err = domains.ViewOf(d, nil, h.Hostname)
	}
	if err != nil {
		h.domainError(w, r, id, err)
		return
	}
	compat.WriteJSON(w, http.StatusOK, domainOf(v, true))
}

// domainUpdate is Resend's PATCH /domains/{id} body.
type domainUpdate struct {
	OpenTracking      *bool           `json:"open_tracking"`
	ClickTracking     *bool           `json:"click_tracking"`
	TrackingSubdomain *string         `json:"tracking_subdomain"`
	TLS               *string         `json:"tls"`
	Capabilities      json.RawMessage `json:"capabilities"`
}

func (h handler) updateDomain(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "updateDomain", true) {
		return
	}
	var b domainUpdate
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		h.Fail(w, r, invalid("the body must be a JSON object"))
		return
	}
	if what := (domainCreate{TLS: b.TLS, Capabilities: b.Capabilities}).unsupported(); what != "" {
		h.Fail(w, r, compat.NotImplemented(Name, h.Docs, what))
		return
	}
	id := r.PathValue("id")
	if _, err := domains.SetTracking(r.Context(), h.Pool, h.DNS, id, b.OpenTracking, b.ClickTracking, b.TrackingSubdomain, h.Hostname, time.Now().UTC()); err != nil {
		h.domainError(w, r, id, err)
		return
	}
	compat.WriteJSON(w, http.StatusOK, map[string]string{"object": "domain", "id": id})
}

func (h handler) verifyDomain(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "verifyDomain", false) {
		return
	}
	id := r.PathValue("id")
	if _, err := domains.Recheck(r.Context(), h.Pool, h.DNS, id, h.Hostname, time.Now().UTC()); err != nil {
		h.domainError(w, r, id, err)
		return
	}
	compat.WriteJSON(w, http.StatusOK, map[string]string{"object": "domain", "id": id})
}
