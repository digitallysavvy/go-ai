//go:build unix && !linux && !darwin

package proctest

import (
	"errors"
	"os"
)

func openPTY() (master, slave *os.File, err error) {
	return nil, nil, errors.New("pty allocation is implemented for linux and darwin only")
}
