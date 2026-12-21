//go:build linux || darwin

package funcjail

import (
	"testing"
)

func init() {
	Register("bench_noop", func(data []byte) ([]byte, error) {
		return data, nil
	})
}

func BenchmarkSandboxOverhead(b *testing.B) {
	ensureSupported(b)
	sb := New(Config{})
	data := []byte("hello")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := sb.Run("bench_noop", data); err != nil {
			b.Fatalf("sandbox run failed: %v", err)
		}
	}
}

func BenchmarkNative(b *testing.B) {
	data := []byte("hello")
	fn, ok := getFunc("bench_noop")
	if !ok {
		b.Fatal("bench_noop not registered")
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := fn(data); err != nil {
			b.Fatalf("native run failed: %v", err)
		}
	}
}
