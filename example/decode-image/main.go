package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/bootjp/funcjail"
)

const (
	decodeFunction = "decode-image"
	maxInputBytes  = 8 << 20
	maxPixels      = 1 << 20
	headerSize     = 8 // Width and height as big-endian uint32s.
)

func init() {
	funcjail.Register(decodeFunction, decodePixels)
}

func main() {
	sb := funcjail.New(funcjail.Config{
		Timeout:        2 * time.Second,
		MaxInputBytes:  maxInputBytes,
		MaxOutputBytes: headerSize + 4*maxPixels,
	})
	httpPort := flag.Int("http-port", 0, "listen on this loopback port instead of reading stdin")
	flag.Parse()
	if *httpPort != 0 {
		server := &http.Server{
			Addr:         fmt.Sprintf("127.0.0.1:%d", *httpPort),
			ReadTimeout:  5 * time.Second,
			WriteTimeout: 10 * time.Second,
			Handler:      imageHandler(sb),
		}
		log.Printf("listening on http://%s", server.Addr)
		log.Fatal(server.ListenAndServe())
	}
	img, err := decodeImage(context.Background(), sb, os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %dx%d\n", img, img.Bounds().Dx(), img.Bounds().Dy())
}

func imageHandler(sb *funcjail.Sandbox) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		img, err := decodeImage(r.Context(), sb, r.Body)
		var readError net.Error
		switch {
		case err == nil:
			fmt.Fprintln(w, img.Bounds())
		case errors.Is(err, funcjail.ErrInputLimit):
			http.Error(w, "image exceeds the input limit", http.StatusRequestEntityTooLarge)
		case errors.Is(err, context.DeadlineExceeded):
			http.Error(w, "image worker timed out", http.StatusGatewayTimeout)
		case errors.As(err, &readError) && readError.Timeout():
			http.Error(w, "request body read timed out", http.StatusRequestTimeout)
		default:
			http.Error(w, "image processing failed", http.StatusInternalServerError)
		}
	})
	return mux
}

func decodePixels(encoded []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	if !validDimensions(cfg.Width, cfg.Height) {
		return nil, fmt.Errorf("image exceeds the pixel limit")
	}

	img, _, err := image.Decode(bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	if bounds.Dx() != cfg.Width || bounds.Dy() != cfg.Height {
		return nil, fmt.Errorf("decoded image dimensions differ from the header")
	}

	pixels := make([]byte, headerSize+4*cfg.Width*cfg.Height)
	binary.BigEndian.PutUint32(pixels[:4], uint32(cfg.Width))
	binary.BigEndian.PutUint32(pixels[4:headerSize], uint32(cfg.Height))
	dst := &image.NRGBA{
		Pix: pixels[headerSize:], Stride: 4 * cfg.Width,
		Rect: image.Rect(0, 0, cfg.Width, cfg.Height),
	}
	draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
	return pixels, nil
}

// The caller controls input read deadlines. The sandbox deadline starts after the read.
func decodeImage(ctx context.Context, sb *funcjail.Sandbox, input io.Reader) (*image.NRGBA, error) {
	encoded, err := io.ReadAll(io.LimitReader(input, maxInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(encoded) > maxInputBytes {
		return nil, funcjail.ErrInputLimit
	}
	result, err := sb.RunContext(ctx, decodeFunction, encoded)
	if err != nil {
		return nil, err
	}
	if len(result) < headerSize {
		return nil, fmt.Errorf("truncated image result header")
	}

	width := int(binary.BigEndian.Uint32(result[:4]))
	height := int(binary.BigEndian.Uint32(result[4:headerSize]))
	if !validDimensions(width, height) || len(result) != headerSize+4*width*height {
		return nil, fmt.Errorf("invalid result dimensions or pixel length")
	}
	return &image.NRGBA{
		Pix: result[headerSize:], Stride: 4 * width,
		Rect: image.Rect(0, 0, width, height),
	}, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 && width <= maxPixels/height
}
