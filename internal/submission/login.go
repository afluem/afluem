package submission

import (
	"errors"

	"github.com/emersion/go-sasl"
)

type loginServer struct {
	check    func(password string) error
	username bool
	done     bool
}

func newLoginServer(check func(password string) error) sasl.Server {
	return &loginServer{check: check}
}

// Next answers AUTH LOGIN: it asks for the username, which it ignores,
// then for the password, which it checks.
func (l *loginServer) Next(response []byte) ([]byte, bool, error) {
	switch {
	case l.done:
		return nil, false, errors.New("submission: unexpected response")
	case !l.username:
		if response == nil {
			return []byte("Username:"), false, nil
		}
		l.username = true
		return []byte("Password:"), false, nil
	}
	l.done = true
	return nil, true, l.check(string(response))
}
