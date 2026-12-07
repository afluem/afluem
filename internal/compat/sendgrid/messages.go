package sendgrid

import (
	"errors"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/messages"
)

// messageObject is the summary of SendGrid's Email Activity
// GET /v3/messages/{msg_id}.
type messageObject struct {
	FromEmail     string `json:"from_email"`
	MsgID         string `json:"msg_id"`
	Subject       string `json:"subject"`
	ToEmail       string `json:"to_email"`
	Status        string `json:"status"`
	OpensCount    int64  `json:"opens_count"`
	ClicksCount   int64  `json:"clicks_count"`
	LastEventTime string `json:"last_event_time"`
}

// status is SendGrid's status of a message: delivered once a server took
// it, not_delivered after a bounce or rejection, processed before.
func status(state string) string {
	switch delivery.State(state) {
	case delivery.StateDelivered, delivery.StateUnsubscribed, delivery.StateComplained:
		return "delivered"
	case delivery.StateBounced, delivery.StateRejected:
		return "not_delivered"
	}
	return "processed"
}

func (h handler) getMessage(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "getMessage", false) {
		return
	}
	id := r.PathValue("id")
	m, err := messages.Get(r.Context(), h.Pool, id)
	if errors.Is(err, messages.ErrNotFound) {
		h.Fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "no message " + id})
		return
	}
	if err != nil {
		h.Fail(w, r, err)
		return
	}
	out := messageObject{MsgID: m.ID.String(), ToEmail: m.Recipient, Status: status(m.State)}
	if m.FromAddress != nil {
		out.FromEmail = *m.FromAddress
	}
	if m.Subject != nil {
		out.Subject = *m.Subject
	}
	last := m.CreatedAt.Time
	if m.LastEventAt.Valid {
		last = m.LastEventAt.Time
	}
	out.LastEventTime = last.UTC().Format(time.RFC3339)
	if m.Engagement != nil {
		out.OpensCount, out.ClicksCount = m.Engagement.Opens, m.Engagement.Clicks
	}
	compat.WriteJSON(w, http.StatusOK, out)
}
