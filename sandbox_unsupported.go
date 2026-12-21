//go:build !linux && !darwin

package sandbox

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

func runWorker() error { return errUnsupported }

func workerResultPipe() *os.File { panic(errUnsupported) }
