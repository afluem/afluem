package delivery

// State is where a message stands for one recipient, as far as its events
// tell. The zero State, StateUnknown, means no event has arrived.
type State string

// Message states.
const (
	StateUnknown      State = ""
	StateAccepted     State = "accepted"
	StateDeferred     State = "deferred"
	StateDelivered    State = "delivered"
	StateBounced      State = "bounced"
	StateRejected     State = "rejected"
	StateUnsubscribed State = "unsubscribed"
	StateComplained   State = "complained"
)

var stateOf = map[Type]State{
	TypeAccepted:     StateAccepted,
	TypeDeferred:     StateDeferred,
	TypeDelivered:    StateDelivered,
	TypeBounced:      StateBounced,
	TypeRejected:     StateRejected,
	TypeUnsubscribed: StateUnsubscribed,
	TypeComplained:   StateComplained,
}

var rank = map[State]int{
	StateUnknown:      0,
	StateAccepted:     1,
	StateDeferred:     2,
	StateDelivered:    3,
	StateBounced:      4,
	StateRejected:     4,
	StateUnsubscribed: 5,
	StateComplained:   6,
}

// Next returns the state of a message in state after event e. Events may
// arrive late and in any order, so a message only moves forward: an event
// whose state ranks at or below the current one leaves it unchanged, and
// an event of an unknown type changes nothing.
//
// The order is accepted, deferred, delivered, then bounced or rejected,
// then unsubscribed, then complained. A bounce outranks a delivery because
// a receiving server can accept a message and return it later. A bounce
// and a rejection share a rank, so neither replaces the other. An
// unsubscribe and a complaint need a delivered message, so they outrank
// every outcome, and a delivery that arrives after a complaint leaves the
// message complained.
func Next(state State, e Event) State {
	to, ok := stateOf[e.Type]
	if !ok {
		return state
	}
	if rank[to] > rank[state] {
		return to
	}
	return state
}
