//go:build !linux && !darwin

package funcjail

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

var errUnsupported = errors.New("sandbox is unsupported on this operating system")

func (s *Sandbox) workerCommand(context.Context) (*exec.Cmd, func(), error) {
	return nil, nil, errUnsupported
}

func prepareWorker() error { return errUnsupported }

func workerResultPipe() *os.File { panic(errUnsupported) }
