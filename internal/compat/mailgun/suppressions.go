package mailgun

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/suppressions"
)

// table is one of Mailgun's suppression tables, read from the instance's
// suppression records of its reasons. The records are the instance's,
// whatever the domain in the path.
type table struct {
	name    string
	reasons []suppression.Reason
	// removed is Mailgun's answer to a removal.
	removed string
}

// tables are Mailgun's bounces, unsubscribes and complaints. A manual
// record, added on the console or through /v1, is an unsubscribe: it
// stops mail to the address the way Mailgun's unsubscribe does.
var tables = map[string]table{
	"bounces":      {"bounces", []suppression.Reason{suppression.ReasonHardBounce}, "Bounced address has been removed"},
	"unsubscribes": {"unsubscribes", []suppression.Reason{suppression.ReasonUnsubscribe, suppression.ReasonManual}, "Unsubscribe event has been removed"},
	"complaints":   {"complaints", []suppression.Reason{suppression.ReasonComplaint}, "Spam complaint has been removed"},
}

// MaxSuppressions is the most records a page lists, as Mailgun's limit.
const MaxSuppressions = 1000

// mailgunDate is the date format of Mailgun's suppression records.
const mailgunDate = "Mon, 02 Jan 2006 15:04:05 MST"

// tableOf is the path's table, answering 501 to a table Afluem does not
// map, such as whitelists.
func (h handler) tableOf(w http.ResponseWriter, r *http.Request) (table, bool) {
	t, ok := tables[r.PathValue("table")]
	if !ok {
		compat.Operation(r.Context(), Name, "unsupported")
		compat.NotImplemented(Provider{}, h.d, w, r, "")
	}
	return t, ok
}

// record is a suppression record in t's shape.
func (t table) record(r suppression.Record) map[string]any {
	out := map[string]any{"address": r.Recipient, "created_at": r.OccurredAt.UTC().Format(mailgunDate)}
	switch t.name {
	case "bounces":
		out["code"] = "550"
		out["error"] = r.Source
	case "unsubscribes":
		out["tags"] = []string{r.Topic}
	}
	return out
}

func (h handler) listSuppressions(w http.ResponseWriter, r *http.Request) {
	t, ok := h.tableOf(w, r)
	if !ok || !h.manage(w, r, "list"+strings.ToUpper(t.name[:1])+t.name[1:], false) {
		return
	}
	if _, ok := h.domain(w, r); !ok {
		return
	}
	q := r.URL.Query()
	limit, offset := 100, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxSuppressions {
			h.invalid(w, r, "limit must be 1 to 1000")
			return
		}
		limit = n
	}
	if v := q.Get("skip"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1<<30 {
			h.invalid(w, r, "the page is not one this API answered")
			return
		}
		offset = n
	}
	reasons := make([]string, len(t.reasons))
	for i, reason := range t.reasons {
		reasons[i] = string(reason)
	}
	page, err := suppressions.List(r.Context(), h.d.Pool, q.Get("term"), reasons, offset, limit)
	if err != nil {
		h.internal(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Records))
	for _, rec := range page.Records {
		items = append(items, t.record(rec.Record))
	}
	link := func(skip int) string {
		v := url.Values{"limit": {strconv.Itoa(limit)}, "skip": {strconv.Itoa(skip)}}
		if term := q.Get("term"); term != "" {
			v.Set("term", term)
		}
		scheme := "https"
		if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
			scheme = "http"
		}
		return scheme + "://" + r.Host + compat.Prefix + Name + "/v3/" + r.PathValue("domain") + "/" + t.name + "?" + v.Encode()
	}
	last := max(0, (page.Total-1)/limit*limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"paging": map[string]string{
			"first": link(0), "last": link(last), "next": link(offset + limit), "previous": link(max(0, offset-limit)),
		},
	})
}

// active is the address's active records in t.
func (h handler) active(r *http.Request, t table, address string) ([]suppression.Record, error) {
	found, err := suppressions.Get(r.Context(), h.d.Pool, address, time.Now())
	if errors.Is(err, suppressions.ErrNotSuppressed) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []suppression.Record
	for _, rec := range found.Records {
		if slices.Contains(t.reasons, rec.Reason) {
			out = append(out, rec.Record)
		}
	}
	return out, nil
}

func (h handler) getSuppression(w http.ResponseWriter, r *http.Request) {
	t, ok := h.tableOf(w, r)
	if !ok || !h.manage(w, r, "get"+strings.ToUpper(t.name[:1])+t.name[1:], false) {
		return
	}
	if _, ok := h.domain(w, r); !ok {
		return
	}
	address := r.PathValue("address")
	recs, err := h.active(r, t, address)
	if err != nil {
		h.internal(w, r, err)
		return
	}
	if len(recs) == 0 {
		h.fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "Address not found in " + t.name + " table"})
		return
	}
	out := t.record(recs[0])
	if t.name == "unsubscribes" {
		topics := []string{}
		for _, rec := range recs {
			topics = append(topics, rec.Topic)
		}
		out["tags"] = topics
	}
	writeJSON(w, http.StatusOK, out)
}

// unsubscribe is one address of a create request and its topics.
type unsubscribe struct {
	Address string   `json:"address"`
	Tag     string   `json:"tag"`
	Tags    []string `json:"tags"`
}

// unsubscribes reads a create request: a JSON array, or the address and
// tag fields of a form.
func (h handler) unsubscribes(w http.ResponseWriter, r *http.Request) ([]unsubscribe, bool) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "application/json" {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			h.invalid(w, r, "the request body could not be read")
			return nil, false
		}
		var out []unsubscribe
		if err := json.Unmarshal(b, &out); err != nil {
			var one unsubscribe
			if json.Unmarshal(b, &one) != nil {
				h.invalid(w, r, "the body must be a JSON array of unsubscribes")
				return nil, false
			}
			out = []unsubscribe{one}
		}
		return out, true
	}
	f, ok := h.parse(w, r)
	if !ok {
		return nil, false
	}
	return []unsubscribe{{Address: f.values.Get("address"), Tag: f.values.Get("tag")}}, true
}

// createSuppression adds unsubscribes as manual records; Afluem records
// bounces and complaints only from delivery events.
func (h handler) createSuppression(w http.ResponseWriter, r *http.Request) {
	t, ok := h.tableOf(w, r)
	if !ok {
		return
	}
	if t.name != "unsubscribes" {
		compat.Operation(r.Context(), Name, "create"+strings.ToUpper(t.name[:1])+t.name[1:])
		compat.NotImplemented(Provider{}, h.d, w, r, "adding addresses to "+t.name+" (Afluem records them from delivery events; add the address to unsubscribes to stop mail to it)")
		return
	}
	if !h.manage(w, r, "createUnsubscribes", true) {
		return
	}
	if _, ok := h.domain(w, r); !ok {
		return
	}
	list, ok := h.unsubscribes(w, r)
	if !ok {
		return
	}
	if len(list) == 0 || len(list) > MaxSuppressions {
		h.invalid(w, r, "send 1 to 1000 unsubscribes")
		return
	}
	now := time.Now()
	for _, u := range list {
		topics := u.Tags
		if u.Tag != "" {
			topics = append(topics, u.Tag)
		}
		if len(topics) == 0 {
			topics = []string{suppression.AllMail}
		}
		for _, topic := range topics {
			_, err := suppressions.Add(r.Context(), h.d.Pool, u.Address, topic, "mailgun API", now)
			switch {
			case err == nil, errors.Is(err, suppressions.ErrAlreadySuppressed):
			case errors.Is(err, suppressions.ErrInvalid), errors.Is(err, suppression.ErrInvalidRecord):
				h.invalid(w, r, "address must be an email address and tag a topic name or *")
				return
			default:
				h.internal(w, r, err)
				return
			}
		}
	}
	message := "Address has been added to the unsubscribes table"
	if len(list) > 1 {
		message = strconv.Itoa(len(list)) + " addresses have been added to the unsubscribes table"
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": message, "address": list[0].Address})
}

// removeSuppression revokes the address's active records in the table;
// for unsubscribes, a tag revokes only that topic's.
func (h handler) removeSuppression(w http.ResponseWriter, r *http.Request) {
	t, ok := h.tableOf(w, r)
	if !ok || !h.manage(w, r, "remove"+strings.ToUpper(t.name[:1])+t.name[1:], true) {
		return
	}
	if _, ok := h.domain(w, r); !ok {
		return
	}
	address := r.PathValue("address")
	recs, err := h.active(r, t, address)
	if err != nil {
		h.internal(w, r, err)
		return
	}
	tag := r.URL.Query().Get("tag")
	list := suppressions.New(h.d.Pool)
	removed := 0
	for _, rec := range recs {
		if tag != "" && rec.Topic != tag {
			continue
		}
		if _, err := list.Revoke(r.Context(), rec.Key()); err != nil {
			h.internal(w, r, err)
			return
		}
		removed++
	}
	if removed == 0 {
		h.fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "Address not found in " + t.name + " table"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": t.removed, "address": address})
}
