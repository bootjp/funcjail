# go-sandbox

Run registered Go functions in short-lived workers with bounded input, output, and execution time. The application and its registered functions are trusted code. Request data can be untrusted.

## Example

```go
package main

import (
    "context"
    "fmt"
    "log"
    "strings"
    "time"

    "github.com/bootjp/go-sandbox"
)

func init() {
    sandbox.Register("upcase", func(data []byte) ([]byte, error) {
        return []byte(strings.ToUpper(string(data))), nil
    })
}

func main() {
    sb := sandbox.New(sandbox.Config{
        Timeout:        2 * time.Second,
        MaxInputBytes:  4096,
        MaxOutputBytes: 4096,
    })
    ctx, cancel := context.WithTimeout(context.Background(), time.Second)
    defer cancel()
    out, err := sb.RunContext(ctx, "upcase", []byte("hello"))
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(string(out))
}
```

Run the checked-in example with `CGO_ENABLED=0 go run ./example`. It prints `HELLO`. This call has a one-second deadline. The sandbox's two-second setting caps any calls with a longer deadline.

Use `errors.Is` to distinguish `sandbox.ErrInputLimit`, `sandbox.ErrOutputLimit`, `context.Canceled`, and `context.DeadlineExceeded`.

Call `New` early in `main` after registration. Workers re-execute the same binary, so trusted code in package initializers and code before `New` also run in the worker. Keep initialization small and avoid opening resources before the worker dispatch. Keep the function name and configuration under application control.

## Decode an image in a worker

The [image example](example/decode-image/main.go) accepts PNG or JPEG from stdin and returns an `*image.NRGBA` to the caller.

```sh
CGO_ENABLED=0 go run ./example/decode-image < input.png
```

The application calls `decodeImage` with the request context and an `io.Reader`:

```go
img, err := decodeImage(ctx, sb, request.Body)
if err != nil {
    return err
}
bounds := img.Bounds()
```

The worker checks the pixel count before decoding. It returns the dimensions and straight-alpha pixel bytes. The caller checks both dimensions and the exact byte count before constructing `image.NRGBA`. The compressed image stays in the worker's decoder. The caller receives untrusted pixel data and raw pixels may take more space than the original file.

## Behavior

- The default deadline is 30 seconds. `RunContext` also honors the caller's deadline and cancellation. `Run` uses the configured deadline.
- Input and the worker result each default to a 64 MiB cap. The result travels on a dedicated pipe and worker stdout is discarded. An oversized result or a failed worker returns an error with no result. Worker diagnostics are capped at 4 KiB.
- `MemoryLimitBytes` is an optional virtual address-space limit. It does not measure resident memory or include a process tree. Setting a limit the OS rejects stops the worker before running the function. Use a container memory limit for aggregate memory.
- `MaxProcesses` defaults to 64 and sets the OS per-user process limit. The scope and exemptions depend on the kernel and real UID. Use a container PID limit for an aggregate process-tree budget.

## Platforms and isolation

- **Linux** requires a pure-Go binary (`CGO_ENABLED=0`) with user, mount, PID, network, IPC and UTS namespaces permitted by the host. Workers use a read-only temporary root, a 32 MiB writable `/tmp`, and minimal devices. Mounts live in the worker's namespace. The worker sets no-new-privileges and drops capabilities before calling the registered function. Terminating the namespace init reaps processes in that PID namespace.
- **macOS** uses Apple's `sandbox-exec` and its system profile. It denies network access and denies regular filesystem writes and allows the null device. The per-call working directory is empty. Read rules depend on the system profile. This backend is suitable for local development where that policy is acceptable. Some macOS versions reject requested address-space limits, in which case the invocation fails.
- Namespace, mount, profile and resource-limit setup failures stop the worker. The library has no unisolated fallback. Test compatibility with the exact policy of any outer container runtime.
- The worker is an application hardening layer. Keep OS and container protections in place. Isolation does not guarantee containment of kernel or runtime vulnerabilities. The response is untrusted if the worker has been compromised.

## Tests

```sh
CGO_ENABLED=0 go test ./...
SANDBOX_REQUIRE_SUPPORTED=1 CGO_ENABLED=0 go test ./...
```

The second command requires the worker to start and exercises the isolation checks. On hosts that block sandbox creation the first command still runs process-independent tests.
