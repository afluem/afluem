package sendgrid

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/suppressions"
)

// MaxListLimit is the most records a suppression list answers at once.
const MaxListLimit = 500

// suppressionList is one of SendGrid's suppression lists and the Afluem
// reason it reads.
type suppressionList struct {
	path, op string
	reason   suppression.Reason
}

// lists are the SendGrid lists Afluem keeps: bounces are hard bounces,
// blocks soft bounces, spam reports complaints, and unsubscribes every
// unsubscribe record. invalid_emails has no Afluem reason and answers 501.
var lists = []suppressionList{
	{"bounces", "Bounces", suppression.ReasonHardBounce},
	{"blocks", "Blocks", suppression.ReasonSoftBounce},
	{"spam_reports", "SpamReports", suppression.ReasonComplaint},
	{"unsubscribes", "Unsubscribes", suppression.ReasonUnsubscribe},
}

// item is a record in the shape of its SendGrid list.
func (l suppressionList) item(r suppression.Record) map[string]any {
	out := map[string]any{"created": r.CreatedAt.Unix(), "email": r.Recipient}
	switch l.reason {
	case suppression.ReasonHardBounce, suppression.ReasonSoftBounce:
		out["reason"], out["status"] = r.Source, ""
	case suppression.ReasonComplaint:
		out["ip"] = ""
	}
	return out
}

// list answers GET /v3/suppression/<list>: limit (at most 500) records
// from offset, the most recent first, or the records of email.
func (h handler) list(l suppressionList) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Manage(w, r, "list"+l.op, false) {
			return
		}
		q := r.URL.Query()
		if q.Get("start_time") != "" || q.Get("end_time") != "" {
			h.Fail(w, r, h.unsupported("start_time", "start_time and end_time on suppression lists: page with limit and offset"))
			return
		}
		if email := q.Get("email"); email != "" {
			h.records(w, r, l, email)
			return
		}
		limit, offset := MaxListLimit, 0
		for name, into := range map[string]*int{"limit": &limit, "offset": &offset} {
			if v := q.Get(name); v != "" {
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 || (name == "limit" && (n == 0 || n > MaxListLimit)) {
					invalid(w, name, name+" must be a whole number, limit from 1 to 500")
					return
				}
				*into = n
			}
		}
		p, err := suppressions.List(r.Context(), h.Pool, "", []string{string(l.reason)}, offset, limit)
		if err != nil {
			h.Fail(w, r, err)
			return
		}
		out := make([]map[string]any, 0, len(p.Records))
		for _, a := range p.Records {
			out = append(out, l.item(a.Record))
		}
		compat.WriteJSON(w, http.StatusOK, out)
	}
}

// get answers GET /v3/suppression/<list>/{email}: an array of the
// address's active records in the list, empty when it has none.
func (h handler) get(l suppressionList) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Manage(w, r, "get"+l.op, false) {
			return
		}
		h.records(w, r, l, r.PathValue("email"))
	}
}

func (h handler) records(w http.ResponseWriter, r *http.Request, l suppressionList, email string) {
	out := []map[string]any{}
	recipient, err := suppression.Normalize(email)
	if err != nil {
		compat.WriteJSON(w, http.StatusOK, out)
		return
	}
	found, err := suppressions.Get(r.Context(), h.Pool, recipient, time.Now())
	if err != nil && !errors.Is(err, suppressions.ErrNotSuppressed) {
		h.Fail(w, r, err)
		return
	}
	for _, a := range found.Records {
		if a.Reason == l.reason {
			out = append(out, l.item(a.Record))
		}
	}
	compat.WriteJSON(w, http.StatusOK, out)
}

// revoke revokes the active records of email that match; it reports how
// many it revoked.
func (h handler) revoke(r *http.Request, email string, match func(suppression.Record) bool) (int, error) {
	recipient, err := suppression.Normalize(email)
	if err != nil {
		return 0, nil
	}
	list := suppressions.New(h.Pool)
	all, err := list.Records(r.Context(), suppressions.Tenant, recipient)
	if err != nil {
		return 0, err
	}
	now, n := time.Now(), 0
	for _, rec := range all {
		if !rec.Active(now) || !match(rec) {
			continue
		}
		if _, err := list.Revoke(r.Context(), rec.Key()); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// remove answers DELETE /v3/suppression/<list>/{email}: it revokes the
// address's records in the list, as an admin, and answers 204, or 404
// when it has none. The records stay as evidence.
func (h handler) remove(l suppressionList) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.Manage(w, r, "remove"+l.op, true) {
			return
		}
		email := r.PathValue("email")
		n, err := h.revoke(r, email, func(rec suppression.Record) bool { return rec.Reason == l.reason })
		if err != nil {
			h.Fail(w, r, err)
			return
		}
		if n == 0 {
			h.Fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: email + " is not on the " + l.path + " list"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// global reports whether rec is a global unsubscribe: an unsubscribe
// record for all mail or all marketing mail.
func global(rec suppression.Record) bool {
	return rec.Reason == suppression.ReasonUnsubscribe && (rec.Topic == suppression.AllMail || rec.Topic == suppression.AllMarketing)
}

// addGlobal answers POST /v3/asm/suppressions/global: each address gets an
// unsubscribe record for all marketing mail, which stops every send that
// does not bypass list management.
func (h handler) addGlobal(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "addGlobalUnsubscribes", true) {
		return
	}
	var body struct {
		RecipientEmails []string `json:"recipient_emails"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.RecipientEmails) == 0 {
		invalid(w, "recipient_emails", "recipient_emails must be an array of at least one email address")
		return
	}
	list := suppressions.New(h.Pool)
	added := make([]string, 0, len(body.RecipientEmails))
	for _, email := range body.RecipientEmails {
		recipient, err := suppression.Normalize(email)
		if err != nil {
			invalid(w, "recipient_emails", email+" is not an email address")
			return
		}
		if _, err := list.Suppress(r.Context(), suppression.Record{
			Tenant: suppressions.Tenant, Recipient: recipient, Topic: suppression.AllMarketing,
			Reason: suppression.ReasonUnsubscribe, Source: "sendgrid:asm_global",
		}); err != nil {
			h.Fail(w, r, err)
			return
		}
		added = append(added, recipient)
	}
	compat.WriteJSON(w, http.StatusCreated, map[string][]string{"recipient_emails": added})
}

// getGlobal answers GET /v3/asm/suppressions/global/{email}: the address
// when it has a global unsubscribe, an empty object when not.
func (h handler) getGlobal(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "getGlobalUnsubscribe", false) {
		return
	}
	email := r.PathValue("email")
	recipient, err := suppression.Normalize(email)
	if err != nil {
		compat.WriteJSON(w, http.StatusOK, map[string]string{})
		return
	}
	found, err := suppressions.Get(r.Context(), h.Pool, recipient, time.Now())
	if err != nil && !errors.Is(err, suppressions.ErrNotSuppressed) {
		h.Fail(w, r, err)
		return
	}
	for _, a := range found.Records {
		if global(a.Record) {
			compat.WriteJSON(w, http.StatusOK, map[string]string{"recipient_email": recipient})
			return
		}
	}
	compat.WriteJSON(w, http.StatusOK, map[string]string{})
}

// removeGlobal answers DELETE /v3/asm/suppressions/global/{email}: it
// revokes the address's global unsubscribes and answers 204.
func (h handler) removeGlobal(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "removeGlobalUnsubscribe", true) {
		return
	}
	if _, err := h.revoke(r, r.PathValue("email"), global); err != nil {
		h.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
