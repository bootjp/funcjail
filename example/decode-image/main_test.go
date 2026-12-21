//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/bootjp/funcjail"
)

func TestMain(m *testing.M) {
	if os.Getenv("SANDBOX_WORKER") == "1" {
		funcjail.New(funcjail.Config{})
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestDecodeImage(t *testing.T) {
	if os.Getenv("SANDBOX_REQUIRE_SUPPORTED") != "1" {
		t.Skip("set SANDBOX_REQUIRE_SUPPORTED=1 to exercise the worker")
	}

	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	pixel := color.NRGBA{R: 130, G: 60, B: 20, A: 128}
	src.SetNRGBA(0, 0, pixel)
	sb := funcjail.New(funcjail.Config{
		Timeout:        5 * time.Second,
		MaxInputBytes:  maxInputBytes,
		MaxOutputBytes: headerSize + 4*maxPixels,
	})

	for _, tc := range []struct {
		name   string
		encode func(*bytes.Buffer, image.Image) error
	}{
		{"PNG", func(w *bytes.Buffer, img image.Image) error { return png.Encode(w, img) }},
		{"JPEG", func(w *bytes.Buffer, img image.Image) error { return jpeg.Encode(w, img, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := tc.encode(&encoded, src); err != nil {
				t.Fatal(err)
			}
			img, err := decodeImage(context.Background(), sb, &encoded)
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds() != src.Bounds() || len(img.Pix) != 8 {
				t.Fatalf("decoded bounds = %v, pixel bytes = %d", img.Bounds(), len(img.Pix))
			}
			if tc.name == "PNG" && img.NRGBAAt(0, 0) != pixel {
				t.Fatalf("PNG pixel = %v, want %v", img.NRGBAAt(0, 0), pixel)
			}
		})
	}
}
