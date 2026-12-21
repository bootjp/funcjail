package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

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
		Timeout:        2 * time.Second,
		MaxInputBytes:  4096,
		MaxOutputBytes: 4096,
	})
	out, err := sb.RunContext(context.Background(), "upcase", []byte("hello"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out)) // "HELLO"
}
