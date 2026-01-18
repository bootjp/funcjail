# go-sandbox

Lightweight Go sandbox for running **untrusted input** inside a restricted worker process. The aim is to curb file, network, and process capabilities while keeping integration simple.

## Out of Scope
- Mitigating kernel / LXC / container runtime vulnerabilities.
- Providing VM-grade isolation or defeating host escape chains.

## How it works
- **Linux**: user/mount/UTS/IPC/net/PID namespaces, chroot into an empty dir with only minimal `/dev` and isolated `/tmp`; applies `PR_SET_NO_NEW_PRIVS` and rlimits for memory and process count.
- **macOS**: `sandbox-exec` deny-default profile blocks network and restricts writes to stdout/stderr/null; rlimits enforce memory and process caps. Tests auto-skip when `sandbox-exec` is unavailable or blocked by policy.
- **Env hygiene**: Parent environment is not inherited; a minimal PATH/HOME/LANG plus sandbox flags are passed.
- **Function registry**: Register safe functions by name with `sandbox.Register`; registry is mutex-protected.

## Quick start
```go
package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/bootjp/go-sandbox"
)

func processor(data []byte) ([]byte, error) {
	return []byte(strings.ToUpper(string(data))), nil
}

func init() {
	sandbox.Register("upcase", processor)
}

func main() {
	sb := sandbox.New(sandbox.Config{
		MemoryLimitBytes: 128 << 20, // 128 MiB
		MaxProcesses:     64,
	})
	out, err := sb.Run("upcase", []byte("hello"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out)) // "HELLO"
}
```

## Requirements
- Go 1.22+
- Linux: user namespaces and bind mounts enabled (tests skip if kernel forbids).
- macOS: `sandbox-exec` available.

## Testing
```
go test ./...
```
GitHub Actions runs on `ubuntu-latest` and `macos-latest`; tests skip when the host disallows required isolation features.

## Caveats
- Not a drop-in replacement for containers/VMs; do not use for high-risk malware analysis without additional layers.
- Limits are best-effort; verify behavior on your deployment kernel/security policy.
