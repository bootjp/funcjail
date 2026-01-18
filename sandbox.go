package sandbox

import (
	"os"
	"sync"
)

type SafeFunc func(data []byte) ([]byte, error)

var (
	registry   = make(map[string]SafeFunc)
	registryMu sync.RWMutex
)

// Register adds a function to the sandbox registry. Intended to be called at init.
func Register(name string, fn SafeFunc) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = fn
}

func getFunc(name string) (SafeFunc, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	fn, ok := registry[name]
	return fn, ok
}

type Config struct {
	// MemoryLimitBytes sets per-worker virtual memory limit (address space).
	// 0 disables the limit.
	MemoryLimitBytes uint64
	// MaxProcesses caps fork/exec count for the worker; 0 uses a safe default.
	MaxProcesses uint64
}

type Sandbox struct {
	config Config
}

func New(cfg Config) *Sandbox {
	if cfg.MaxProcesses == 0 {
		cfg.MaxProcesses = 64
	}

	if os.Getenv("SANDBOX_WORKER") == "1" {
		runWorker() // Call the function defined in the OS-specific file
		// Safety net in case runWorker does not exit
		os.Exit(0)
	}
	return &Sandbox{config: cfg}
}
