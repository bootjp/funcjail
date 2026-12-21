# FuncJail

Run trusted, registered Go functions in short-lived child processes to handle untrusted input. Each call has bounded input, output, and execution time.

## Example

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

Run the checked-in example with `CGO_ENABLED=0 go run ./example`. It prints `HELLO`. This call has a one-second deadline. The sandbox's two-second setting caps any calls with a longer deadline.

Use `errors.Is` to distinguish `funcjail.ErrInputLimit`, `funcjail.ErrOutputLimit`, `context.Canceled`, and `context.DeadlineExceeded`.

Call `New` early in `main` after registration. Workers re-execute the same binary, so trusted code in package initializers and code before `New` also run in the worker. Keep initialization small and avoid opening resources before the worker dispatch. Keep the function name and configuration under application control.

## Decode an image in a worker

The [image example](example/decode-image/main.go) accepts PNG or JPEG from stdin and returns an `*image.NRGBA` to the caller.

```sh
CGO_ENABLED=0 go run ./example/decode-image < input.png
```

For HTTP, set the body read deadline at the server. The worker deadline starts after the body has been read.

```go
server := &http.Server{
    Addr:        ":8080",
    ReadTimeout: 5 * time.Second,
    Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        img, err := decodeImage(r.Context(), sb, r.Body)
        if err != nil {
            http.Error(w, "image could not be decoded", http.StatusBadRequest)
            return
        }
        fmt.Fprintln(w, img.Bounds())
    }),
}
```

For other inputs, including the CLI's stdin, the source controls how long reads can block. The example applies its 8 MiB input size limit to every reader, and the worker deadline applies to conversion.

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
