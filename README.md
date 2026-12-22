# FuncJail

Run trusted, registered Go functions in short-lived child processes to handle untrusted input. Each call has bounded input, output, and execution time.

## Quick start

FuncJail builds with Go 1.22 or later. Use a supported Go release with the latest security patches for applications that process untrusted input. Run the commands below from the repository root. On Linux, build with `CGO_ENABLED=0` and use a host that permits the worker's namespace and mount operations. On macOS, the worker requires `/usr/bin/sandbox-exec`. The parent process needs a writable temporary directory. See [platform support](#platform-support) if the worker cannot start.

Run the bundled example:

```sh
CGO_ENABLED=0 go run ./example
# HELLO
```

To add FuncJail to your own Go module, run `go get github.com/bootjp/funcjail` from that module.

## Minimal program

```go
package main

import (
    "context"
    "fmt"
    "log"
    "strings"
    "time"

    "github.com/bootjp/funcjail"
)

func init() {
    funcjail.Register("upcase", func(data []byte) ([]byte, error) {
        return []byte(strings.ToUpper(string(data))), nil
    })
}

func main() {
    sb := funcjail.New(funcjail.Config{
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

The example prints `HELLO`. This call has a one-second deadline. The sandbox's two-second setting caps any calls with a longer deadline.

Use `errors.Is` to distinguish `funcjail.ErrInputLimit`, `funcjail.ErrOutputLimit`, `context.Canceled`, and `context.DeadlineExceeded`.

Workers re-execute the same binary and register the same functions in `init`. Call `New` early in `main`. In the child it sets up the sandbox, runs the registered function, and exits. Open listeners or other resources after `New` returns in the parent. Keep the function name and configuration under application control.

## Decode an image in a worker

The [image example](example/decode-image/main.go) accepts PNG or JPEG from stdin and returns an `*image.NRGBA` to the caller.

```sh
CGO_ENABLED=0 go run ./example/decode-image < example/decode-image/testdata/sample.png
# *image.NRGBA 2x1
```

To try the same decoder over HTTP, start the example on loopback:

```sh
CGO_ENABLED=0 go run ./example/decode-image -http-port 8080
```

In another terminal, POST the raw PNG or JPEG bytes:

```sh
curl --fail-with-body --data-binary @example/decode-image/testdata/sample.png http://127.0.0.1:8080/
# (0,0)-(2,1)
```

Both modes cap the encoded image at 8 MiB. The HTTP server allows five seconds to read the request, including the body, and returns HTTP 413 if the input exceeds the cap. A body read timeout returns 408. Once the input is read, the two-second worker deadline covers worker startup and decoding, with HTTP 504 on expiry. Other processing failures share a generic HTTP 500 response because the sample has no typed error protocol for decoder failures. In CLI mode, stdin can block until the input source finishes.

The worker checks the pixel count before decoding. It returns the dimensions and straight-alpha pixel bytes. The caller checks both dimensions and the exact byte count before constructing `image.NRGBA`. The compressed image stays in the worker's decoder. The caller receives untrusted pixel data and raw pixels may take more space than the original file.

## Behavior

- The default deadline is 30 seconds. `RunContext` also honors the caller's deadline and cancellation. `Run` uses the configured deadline.
- Input and the worker result each default to a 64 MiB cap. The result travels on a dedicated pipe and worker stdout is discarded. An oversized result or a failed worker returns an error with no result. Worker diagnostics are capped at 4 KiB.
- `MemoryLimitBytes` is an optional virtual address-space limit. It does not measure resident memory or include a process tree. Setting a limit the OS rejects stops the worker before running the function. Use a container memory limit for aggregate memory.
- `MaxProcesses` defaults to 64 and sets the OS per-user process limit. The scope and exemptions depend on the kernel and real UID. Use a container PID limit for an aggregate process-tree budget.

## Threat model

The caller, registered functions, and start-up code are trusted. Each invocation starts a separate worker to process untrusted bytes. On Linux the worker uses OS namespaces and a read-only temporary root with a bounded writable scratch area. It sets no-new-privileges and drops capabilities before invoking the registered function. The macOS backend uses the operating system's Seatbelt profile.

Sandbox setup failures stop the worker before invoking the function. Worker output remains untrusted if the worker is compromised. Callers should validate it before parsing, serving, or storing it. Close sensitive descriptors before dispatch, keep startup code small, and retain the outer OS or container security policy. This layer shares its host kernel and relies on that kernel and the outer runtime for protection against escape. Use container or OS controls for aggregate resource limits across concurrent workers.

## Platform support

| Environment | Requirements and verification |
| --- | --- |
| Native Linux | Build with `CGO_ENABLED=0`. The host must permit the worker's namespace and mount operations. Tested in Ubuntu CI and a native Linux ARM64 VM. Worker setup fails when host policy disallows those operations. Ubuntu CI temporarily adjusts AppArmor user-namespace restrictions on its disposable runner for the native isolation test. |
| macOS | Requires Apple's `sandbox-exec`. The profile denies network access, subprocess creation, and regular filesystem writes, and allows the null device. Read access depends on the OS profile. Intended for local development and tested in macOS CI. Requested address-space limits may be rejected by the OS. |
| gVisor | An ARM64 pod with non-root execution, `RuntimeDefault` seccomp, a read-only root, and all capabilities dropped rejected worker startup. Check compatibility with the exact target policy. Defer adoption wherever worker startup requires relaxing the outer sandbox. |
| Other operating systems | Worker startup returns an unsupported-platform error. |

Report security concerns via the [security policy](SECURITY.md).

## Tests

```sh
CGO_ENABLED=0 go test ./...
SANDBOX_REQUIRE_SUPPORTED=1 CGO_ENABLED=0 go test ./...
```

The second command requires the worker to start and exercises both the isolation checks and the PNG/JPEG example. The first command skips the example’s real-worker test and permits skips for specific, recognized environment restrictions. Ambiguous worker startup errors fail the test.

## License

[MIT](LICENSE)
