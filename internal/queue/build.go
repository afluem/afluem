package queue

import (
	"bytes"
	"context"
	"crypto"
	"fmt"

	"github.com/afluem/carrier"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/track/links"
)

// signer signs messages with the DKIM key of one sending domain.
type signer struct {
	domain store.Domain
	key    crypto.Signer
}

func (s signer) sign(raw []byte) ([]byte, error) {
	var signed bytes.Buffer
	if err := dkim.Sign(&signed, bytes.NewReader(raw), &dkim.SignOptions{
		Domain: s.domain.Name, Selector: s.domain.DkimSelector, Signer: s.key, Hash: crypto.SHA256,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: dkim.CanonicalizationRelaxed,
		HeaderKeys: signedHeaders,
	}); err != nil {
		return nil, fmt.Errorf("queue: sign: %w", err)
	}
	return signed.Bytes(), nil
}

// tracked rewrites raw for the recipient of queue row id when the body
// tracks opens or clicks, and returns raw unchanged otherwise.
func tracked(keys *links.Keys, body store.MtaBody, id uuid.UUID) ([]byte, error) {
	if body.TrackHost == nil || keys == nil {
		return body.Raw, nil
	}
	l := links.Set{
		Keys: keys, Host: *body.TrackHost, QueueID: id, Opens: body.TrackOpens, Clicks: body.TrackClicks,
		Unsubscribe: links.UnsubscribeURLs(body.Raw),
	}
	raw, _, err := links.Rewrite(body.Raw, l.HTML)
	if err != nil {
		return nil, fmt.Errorf("queue: track the links: %w", err)
	}
	return raw, nil
}

// build turns claimed rows into items: each row's message is its body,
// stored once for every recipient, with the recipient's tracked links
// when the body tracks, signed with the sending domain's DKIM key. A
// body that does not track is signed once for the batch. A row whose
// message cannot be built, such as one whose sending domain was removed,
// is left out and put back with the reason after its backoff.
func (n *Node) build(ctx context.Context, rows []store.MtaQueue) ([]port.Item, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	db := store.New(n.Pool)
	var ids []pgtype.UUID
	var names []string
	seenBody, seenName := map[pgtype.UUID]bool{}, map[string]bool{}
	for _, r := range rows {
		if !seenBody[r.BodyID] {
			seenBody[r.BodyID] = true
			ids = append(ids, r.BodyID)
		}
		if !seenName[r.SendingDomain] {
			seenName[r.SendingDomain] = true
			names = append(names, r.SendingDomain)
		}
	}
	list, err := db.GetMTABodies(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("queue: read the bodies: %w", err)
	}
	bodies := make(map[pgtype.UUID]store.MtaBody, len(list))
	for _, b := range list {
		bodies[b.ID] = b
	}
	ds, err := db.ListSendingDomains(ctx, names)
	if err != nil {
		return nil, fmt.Errorf("queue: read the sending domains: %w", err)
	}
	signers := map[string]signer{}
	failed := map[string]error{}
	for _, d := range ds {
		key, err := domains.PrivateKey(n.Secrets, d)
		if err != nil {
			failed[d.Name] = fmt.Errorf("the DKIM key of %s: %w", d.Name, err)
			continue
		}
		signers[d.Name] = signer{domain: d, key: key}
	}
	shared := map[pgtype.UUID][]byte{}
	items := make([]port.Item, 0, len(rows))
	for _, r := range rows {
		raw, err := n.message(r, bodies[r.BodyID], signers, failed, shared)
		if err != nil {
			n.putBack(ctx, r, "build: "+err.Error(), n.backoff(r.Attempts))
			continue
		}
		items = append(items, port.Item{Item: carrier.Item{
			ID: r.ID.String(), Domain: r.RecipientDomain,
			Message: carrier.Message{From: r.MailFrom, To: []string{r.Recipient}, Raw: raw},
			Claim:   store.Deref(r.Claim),
		}})
	}
	return items, nil
}

func (n *Node) message(r store.MtaQueue, body store.MtaBody, signers map[string]signer, failed map[string]error, shared map[pgtype.UUID][]byte) ([]byte, error) {
	s, ok := signers[r.SendingDomain]
	if !ok {
		if err := failed[r.SendingDomain]; err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s is no longer a sending domain of this instance", r.SendingDomain)
	}
	if body.TrackHost == nil || n.Tracking == nil {
		if signed, ok := shared[r.BodyID]; ok {
			return signed, nil
		}
		signed, err := s.sign(body.Raw)
		if err != nil {
			return nil, err
		}
		shared[r.BodyID] = signed
		return signed, nil
	}
	raw, err := tracked(n.Tracking, body, r.ID.Bytes)
	if err != nil {
		return nil, err
	}
	return s.sign(raw)
}
