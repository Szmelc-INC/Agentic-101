//go:build !unix || solaris || aix

package autopilot

import (
	"errors"
	"os"
)

// flock fails: without a lock two ticks could start the same worker.
func flock(*os.File, bool) (bool, error) {
	return false, errors.New("the autopilot needs flock(2), which this system lacks")
}
