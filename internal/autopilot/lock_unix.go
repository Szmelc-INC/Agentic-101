//go:build unix && !solaris && !aix

package autopilot

import (
	"errors"
	"os"
	"syscall"
)

// flock locks f until it is closed; false without an error = held by someone else.
func flock(f *os.File, wait bool) (bool, error) {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	err := syscall.Flock(int(f.Fd()), how)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
