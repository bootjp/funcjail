//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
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

func TestReadDeadlineBeforeWorker(t *testing.T) {
	sb := funcjail.New(funcjail.Config{})
	readResult := make(chan error, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := decodeImage(r.Context(), sb, r.Body)
		readResult <- err
		http.Error(w, "image could not be decoded", http.StatusBadRequest)
	}))
	server.Config.ReadTimeout = 250 * time.Millisecond
	server.Start()
	defer server.Close()

	conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 8\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-readResult:
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("expected body read timeout, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop reading the incomplete body")
	}
}

func TestDecodeImageRejectsInputOverExampleLimit(t *testing.T) {
	sb := funcjail.New(funcjail.Config{MaxInputBytes: 2 * maxInputBytes})
	input := bytes.NewReader(make([]byte, maxInputBytes+2))
	img, err := decodeImage(context.Background(), sb, input)
	if img != nil || !errors.Is(err, funcjail.ErrInputLimit) {
		t.Fatalf("expected input limit error before worker start, got %v, %v", img, err)
	}
	if input.Len() != 1 {
		t.Fatalf("the example read past its size probe: %d bytes unread", input.Len())
	}
}
