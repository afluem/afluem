package mta

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/afluem/bounce"
	"github.com/afluem/carrier"

	"github.com/afluem/afluem/internal/delivery"
)

func TestReadOutcome(t *testing.T) {
	refused := &carrier.Error{Stage: bounce.StageRCPT, Reply: carrier.Reply{Code: 550, Enhanced: "5.1.1", Text: "no such user"},
		Result: bounce.Result{Failure: bounce.FailurePermanent, Category: bounce.CategoryRecipientUnknown, RulesVersion: 3}}
	nullMX := &carrier.Error{Stage: bounce.StageRCPT, Reply: carrier.Reply{Code: 556, Text: "accepts no mail"},
		Result: bounce.Result{Failure: bounce.FailurePermanent, Category: bounce.CategoryDomainUnknown}}
	unknown := &carrier.Error{Stage: bounce.StageDATA, Temporary: true, Reply: carrier.Reply{Code: 451, Text: "try later"},
		Result: bounce.Result{Failure: bounce.FailureTemporary, Category: bounce.CategoryUnknown}}
	for _, tc := range []struct {
		name string
		out  carrier.Outcome
		want attemptOf
	}{
		{"delivered", carrier.Outcome{Status: carrier.StatusDelivered, Result: carrier.Result{Reply: carrier.Reply{Code: 250, Text: "ok", QueueID: "Q1"}},
			Sessions: []carrier.SessionLog{{Host: "mxa.example.org"}}},
			attemptOf{typ: delivery.TypeDelivered, reply: delivery.Reply{Code: 250, Text: "ok", RemoteMTA: "mxa.example.org", ProviderMessageID: "Q1"}}},
		{"bounced", carrier.Outcome{Status: carrier.StatusBounced, Err: refused, Sessions: []carrier.SessionLog{{Host: "mxa.example.org"}}},
			attemptOf{typ: delivery.TypeBounced, reply: delivery.Reply{Code: 550, Enhanced: "5.1.1", Text: "no such user", RemoteMTA: "mxa.example.org"},
				classification: delivery.Classification{Failure: bounce.FailurePermanent, Category: bounce.CategoryRecipientUnknown, Code: "5.1.1", RulesVersion: 3}}},
		{"code only", carrier.Outcome{Status: carrier.StatusBounced, Err: nullMX},
			attemptOf{typ: delivery.TypeBounced, reply: delivery.Reply{Code: 556, Text: "accepts no mail"},
				classification: delivery.Classification{Failure: bounce.FailurePermanent, Category: bounce.CategoryDomainUnknown, Code: "556"}}},
		{"unclassified", carrier.Outcome{Status: carrier.StatusDeferred, Err: unknown},
			attemptOf{typ: delivery.TypeDeferred, reply: delivery.Reply{Code: 451, Text: "try later"},
				classification: delivery.Classification{Failure: bounce.FailureTemporary, Category: bounce.CategoryUnknown}}},
		{"no reply", carrier.Outcome{Status: carrier.StatusDeferred, Err: &carrier.Error{Stage: bounce.StageConnect, Temporary: true, Session: true, Err: errors.New("refused")}},
			attemptOf{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: "carrier: CONNECT: refused"}}},
		{"paused", carrier.Outcome{Status: carrier.StatusDeferred, Err: &carrier.Error{Temporary: true, Err: carrier.ErrPaused}},
			attemptOf{note: (&carrier.Error{Temporary: true, Err: carrier.ErrPaused}).Error(), wait: true}},
		{"rate", carrier.Outcome{Status: carrier.StatusDeferred, Err: &carrier.Error{Temporary: true, Err: fmt.Errorf("%w for 2s", carrier.ErrRateLimited)}},
			attemptOf{note: (&carrier.Error{Temporary: true, Err: fmt.Errorf("%w for 2s", carrier.ErrRateLimited)}).Error(), wait: true}},
		{"held", carrier.Outcome{Status: carrier.StatusDeferred, Err: &carrier.Error{Temporary: true, Err: fmt.Errorf("TLS policy: %w", held("no address %s", "ready"))}},
			attemptOf{note: "no address ready", held: true}},
		{"held until", carrier.Outcome{Status: carrier.StatusDeferred, Err: &carrier.Error{Temporary: true, Err: carrier.DeferUntil(time.Now(), held("warm-up limit"))}},
			attemptOf{note: "warm-up limit", held: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readOutcome(tc.out); got != tc.want {
				t.Errorf("readOutcome = %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
