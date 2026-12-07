package webhooks

import "context"

// Once settles stalled and expired deliveries and sends one claim of due
// deliveries of each enabled endpoint; it reports how many it sent.
func (s *Sender) Once(ctx context.Context) (int, error) {
	s.start()
	ids, err := s.settle(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, id := range ids {
		n, err := s.wave(ctx, id)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
