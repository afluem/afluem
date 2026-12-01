package delivery

import "testing"

func TestNext(t *testing.T) {
	tests := []struct {
		name  string
		state State
		event Type
		want  State
	}{
		{"first event accepted", StateUnknown, TypeAccepted, StateAccepted},
		{"first event delivered", StateUnknown, TypeDelivered, StateDelivered},
		{"first event complained", StateUnknown, TypeComplained, StateComplained},
		{"accepted then deferred", StateAccepted, TypeDeferred, StateDeferred},
		{"deferred again", StateDeferred, TypeDeferred, StateDeferred},
		{"deferred then delivered", StateDeferred, TypeDelivered, StateDelivered},
		{"deferred then bounced", StateDeferred, TypeBounced, StateBounced},
		{"accepted then rejected", StateAccepted, TypeRejected, StateRejected},
		{"delivered then complained", StateDelivered, TypeComplained, StateComplained},
		{"delivered then unsubscribed", StateDelivered, TypeUnsubscribed, StateUnsubscribed},
		{"unsubscribed then complained", StateUnsubscribed, TypeComplained, StateComplained},
		{"delivered then bounced later", StateDelivered, TypeBounced, StateBounced},
		{"late accepted after delivered", StateDelivered, TypeAccepted, StateDelivered},
		{"late deferred after delivered", StateDelivered, TypeDeferred, StateDelivered},
		{"late deferred after bounced", StateBounced, TypeDeferred, StateBounced},
		{"late delivered after bounced", StateBounced, TypeDelivered, StateBounced},
		{"late delivered after complained", StateComplained, TypeDelivered, StateComplained},
		{"late accepted after complained", StateComplained, TypeAccepted, StateComplained},
		{"unsubscribed after complained", StateComplained, TypeUnsubscribed, StateComplained},
		{"bounced does not replace rejected", StateRejected, TypeBounced, StateRejected},
		{"rejected does not replace bounced", StateBounced, TypeRejected, StateBounced},
		{"unknown type", StateDelivered, Type("opened"), StateDelivered},
		{"unknown type on a new message", StateUnknown, Type(""), StateUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Next(tt.state, Event{Type: tt.event}); got != tt.want {
				t.Errorf("Next(%q, %q) = %q, want %q", tt.state, tt.event, got, tt.want)
			}
		})
	}
}

func TestNextNeverMovesBackwards(t *testing.T) {
	types := []Type{TypeAccepted, TypeDeferred, TypeDelivered, TypeBounced, TypeRejected, TypeUnsubscribed, TypeComplained}
	for state := range rank {
		for _, typ := range types {
			if got := Next(state, Event{Type: typ}); rank[got] < rank[state] {
				t.Errorf("Next(%q, %q) = %q moves backwards", state, typ, got)
			}
		}
	}
}

func TestEveryTypeHasAState(t *testing.T) {
	for typ, state := range stateOf {
		if _, ok := rank[state]; !ok {
			t.Errorf("type %q maps to state %q without a rank", typ, state)
		}
	}
	if len(stateOf) != 7 {
		t.Errorf("stateOf has %d types, want 7", len(stateOf))
	}
}
