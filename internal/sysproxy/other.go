//go:build (darwin && (!cgo || ios || macvpn)) || android || (!darwin && !windows && !linux)

package sysproxy

type native struct{}

func (native) primary() (string, error)             { return "", ErrUnavailable }
func (native) read(string) (state, error)           { return nil, ErrUnavailable }
func (native) change(string, state, state) error    { return ErrUnavailable }
func (native) sequence(state, int) ([]state, error) { return nil, ErrUnavailable }
