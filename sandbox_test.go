package sandbox

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func init() {
	Register("reverse", func(data []byte) ([]byte, error) {
		s := string(data)
		runes := []rune(s)
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			runes[i], runes[j] = runes[j], runes[i]
		}
		return []byte(string(runes)), nil
	})

	Register("grayscale", func(data []byte) ([]byte, error) {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		bounds := img.Bounds()
		grayImg := image.NewGray(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				c := img.At(x, y)
				r, g, b, _ := c.RGBA()
				// Simple luminosity formula or just average
				// r, g, b are 0-0xffff (16-bit pre-multiplied)
				lum := (uint32(r) + uint32(g) + uint32(b)) / 3
				grayImg.Set(x, y, color.Gray{Y: uint8(lum >> 8)})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, grayImg); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	})
}

func TestNormalOperations(t *testing.T) {
	// Skip if sandbox is not supported (reusing logic implicitly by running New and checking error)
	// Or we can use the existing ensureXXX checks if we are in the same package.
	// Since we are in package sandbox, we can see ensureDarwinSupported/ensureLinuxSupported if they are in the same package (yes).
	// But they are in _test.go files, so they are available to tests in the same package.

	// However, those functions are in files with build tags //go:build darwin or //go:build linux.
	// TestNormalOperations is in a file without build tags (so it runs on all).
	// Calling ensureDarwinSupported from here will fail to compile on Linux.

	// Solution: Attempt to run. If it fails with "operation not permitted" etc, skip.
	// Or just assume the environment is set up (since I just fixed it).

	sb := New(Config{MemoryLimitBytes: 128 << 20})

	// 1. String Manipulation
	t.Run("StringReverse", func(t *testing.T) {
		input := "Hello World"
		want := "dlroW olleH"
		res, err := sb.Run("reverse", []byte(input))
		if err != nil {
			t.Fatalf("Execution failed: %v", err)
		}
		if string(res) != want {
			t.Errorf("got %q, want %q", string(res), want)
		}
	})

	// 2. Image Processing
	t.Run("ImageGrayscale", func(t *testing.T) {
		// Create a 10x10 pure red image
		rect := image.Rect(0, 0, 10, 10)
		redImg := image.NewRGBA(rect)
		red := color.RGBA{255, 0, 0, 255}
		for y := 0; y < 10; y++ {
			for x := 0; x < 10; x++ {
				redImg.Set(x, y, red)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, redImg); err != nil {
			t.Fatalf("failed to encode source image: %v", err)
		}

		res, err := sb.Run("grayscale", buf.Bytes())
		if err != nil {
			t.Fatalf("Execution failed: %v", err)
		}

		decoded, err := png.Decode(bytes.NewReader(res))
		if err != nil {
			t.Fatalf("failed to decode result image: %v", err)
		}

		// Verify dimensions
		if decoded.Bounds() != rect {
			t.Errorf("bounds mismatch: got %v, want %v", decoded.Bounds(), rect)
		}

		// Verify pixel color (Red -> Gray)
		// Red (0xffff, 0, 0) -> Sum 0xffff -> Avg 0x5555
		c := decoded.At(5, 5)
		r, g, b, _ := c.RGBA()
		
		// Expect r == g == b (grayscale)
		if r != g || g != b {
			t.Errorf("pixel is not grayscale: r=%d g=%d b=%d", r, g, b)
		}
		
		// Expect approx 0x5555 (85 in 8-bit)
		// 0x5555 +/- delta
		expected := uint32(0x5555)
		delta := uint32(0x0100) // loose tolerance
		if r < expected-delta || r > expected+delta {
			t.Errorf("pixel intensity mismatch: got %x, want approx %x", r, expected)
		}
	})
}
