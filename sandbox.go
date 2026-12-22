package funcjail

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// SafeFunc processes input inside a worker. Register only trusted functions.
type SafeFunc func(data []byte) ([]byte, error)

var (
	ErrInputLimit  = errors.New("sandbox input exceeds limit")
	ErrOutputLimit = errors.New("sandbox output exceeds limit")

	registry   = make(map[string]SafeFunc)
	registryMu sync.RWMutex
)

// Register adds a function to the worker registry. Call it before New.
func Register(name string, fn SafeFunc) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = fn
}

func getFunc(name string) (SafeFunc, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	fn, ok := registry[name]
	return fn, ok && fn != nil
}

type Config struct {
	// MemoryLimitBytes limits worker virtual address space. Zero disables it.
	MemoryLimitBytes uint64
	// MaxProcesses sets the OS per-user process limit. Zero selects 64.
	MaxProcesses uint64
	// Timeout limits a call, including worker startup. Zero selects 30 seconds.
	Timeout time.Duration
	// MaxInputBytes and MaxOutputBytes each default to 64 MiB.
	MaxInputBytes  int64
	MaxOutputBytes int64
}

type Sandbox struct {
	config Config
}

// New initializes a sandbox. In a worker it dispatches the registered function and exits.
func New(cfg Config) *Sandbox {
	if os.Getenv("SANDBOX_WORKER") == "1" {
		if err := prepareWorker(); err != nil {
			fmt.Fprintln(os.Stderr, "sandbox worker setup:", err)
			if errors.Is(err, errWorkerEnvironment) {
				os.Exit(workerEnvironmentStatus)
			}
			os.Exit(1)
		}
		if err := runFunction(); err != nil {
			if errors.Is(err, ErrOutputLimit) {
				os.Exit(workerOutputLimitStatus)
			}
			fmt.Fprintln(os.Stderr, "sandbox worker:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if cfg.MaxProcesses == 0 {
		cfg.MaxProcesses = 64
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxInputBytes == 0 {
		cfg.MaxInputBytes = 64 << 20
	}
	if cfg.MaxOutputBytes == 0 {
		cfg.MaxOutputBytes = 64 << 20
	}
	return &Sandbox{config: cfg}
}

// Run invokes a worker with the configured timeout.
func (s *Sandbox) Run(name string, input []byte) ([]byte, error) {
	return s.RunContext(context.Background(), name, input)
}

// RunContext invokes a worker with the earlier of the context and sandbox deadlines.
func (s *Sandbox) RunContext(ctx context.Context, name string, input []byte) ([]byte, error) {
	if s.config.Timeout <= 0 || s.config.MaxInputBytes <= 0 || s.config.MaxInputBytes == math.MaxInt64 || s.config.MaxOutputBytes <= 0 || s.config.MaxOutputBytes > math.MaxInt64-resultHeaderBytes {
		return nil, errors.New("invalid sandbox deadline or byte limits")
	}
	if ctx == nil {
		return nil, errors.New("nil sandbox context")
	}
	if int64(len(input)) > s.config.MaxInputBytes {
		return nil, ErrInputLimit
	}
	if _, ok := getFunc(name); !ok {
		return nil, fmt.Errorf("sandbox function %q is not registered", name)
	}

	deadline, release := context.WithTimeout(ctx, s.config.Timeout)
	defer release()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cmd, cleanup, err := s.workerCommand(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	cmd.Env = append(cmd.Env,
		"PATH=/usr/bin:/bin", "HOME=/tmp", "LANG=C",
		"SANDBOX_WORKER=1", "SANDBOX_FUNC="+name,
		"SANDBOX_MEM="+strconv.FormatUint(s.config.MemoryLimitBytes, 10),
		"SANDBOX_MAXPROC="+strconv.FormatUint(s.config.MaxProcesses, 10),
		"SANDBOX_INPUT="+strconv.FormatInt(s.config.MaxInputBytes, 10),
		"SANDBOX_OUTPUT="+strconv.FormatInt(s.config.MaxOutputBytes, 10),
	)
	resultReader, resultWriter, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("open result pipe: %w", err)
	}
	defer resultReader.Close()
	defer resultWriter.Close()

	cmd.Stdin = bytes.NewReader(input)
	cmd.ExtraFiles = []*os.File{resultWriter}
	stderr := &limitedOutput{remaining: 4096}
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		return nil, fmt.Errorf("start sandbox worker: %w", err)
	}
	_ = resultWriter.Close()
	stopReading := context.AfterFunc(ctx, func() { _ = resultReader.Close() })
	defer stopReading()
	out := &limitedOutput{
		remaining: s.config.MaxOutputBytes + resultHeaderBytes,
		overflow:  func() { cancel(ErrOutputLimit) },
	}
	readDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(out, resultReader)
		readDone <- err
	}()

	waitErr := cmd.Wait()
	// Reap the worker before returning. A descendant retaining the result FD
	// cannot keep the reader open indefinitely.
	if err := resultReader.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		_ = resultReader.Close()
	}
	readErr := <-readDone
	if err := waitErr; err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		if isOutputLimit(err) {
			return nil, ErrOutputLimit
		}
		if stderr.buffer.String() != "" {
			return nil, fmt.Errorf("sandbox worker exit: %w: %s", err, stderr.buffer.String())
		}
		return nil, fmt.Errorf("sandbox worker exit: %w", err)
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	if readErr != nil {
		return nil, fmt.Errorf("read sandbox result: %w", readErr)
	}
	result := out.buffer.Bytes()
	if len(result) < resultHeaderBytes ||
		binary.BigEndian.Uint64(result[:resultHeaderBytes]) != uint64(len(result)-resultHeaderBytes) {
		return nil, errors.New("incomplete sandbox result")
	}
	return result[resultHeaderBytes:], nil
}

type limitedOutput struct {
	buffer    bytes.Buffer
	remaining int64
	overflow  func()
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if int64(n) > w.remaining {
		p = p[:w.remaining]
		if w.overflow != nil {
			w.overflow()
		}
	}
	if _, err := w.buffer.Write(p); err != nil {
		return 0, err
	}
	w.remaining -= int64(len(p))
	return n, nil
}

func runFunction() error {
	inputLimit, err := strconv.ParseInt(os.Getenv("SANDBOX_INPUT"), 10, 64)
	if err != nil || inputLimit <= 0 || inputLimit == math.MaxInt64 {
		return errors.New("invalid worker input limit")
	}
	outputLimit, err := strconv.ParseInt(os.Getenv("SANDBOX_OUTPUT"), 10, 64)
	if err != nil || outputLimit <= 0 {
		return errors.New("invalid worker output limit")
	}
	result := workerResultPipe()
	defer result.Close()
	fn, ok := getFunc(os.Getenv("SANDBOX_FUNC"))
	if !ok {
		return errors.New("worker function is not registered")
	}
	input, err := io.ReadAll(io.LimitReader(os.Stdin, inputLimit+1))
	if err != nil {
		return err
	}
	if int64(len(input)) > inputLimit {
		return ErrInputLimit
	}
	output, err := fn(input)
	if err != nil {
		return err
	}
	if int64(len(output)) > outputLimit {
		// Report an overflow without sending the oversized response to the parent.
		return ErrOutputLimit
	}
	var header [resultHeaderBytes]byte
	binary.BigEndian.PutUint64(header[:], uint64(len(output)))
	if _, err := result.Write(header[:]); err != nil {
		return err
	}
	_, err = result.Write(output)
	return err
}

const (
	resultHeaderBytes       = 8
	workerOutputLimitStatus = 23
	workerEnvironmentStatus = 24
)

var errWorkerEnvironment = errors.New("worker environment does not permit isolation")

func isOutputLimit(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == workerOutputLimitStatus
}
