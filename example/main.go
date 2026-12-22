package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/bootjp/funcjail"
)

func processor(data []byte) ([]byte, error) {
	return []byte(strings.ToUpper(string(data))), nil
}

func init() {
	funcjail.Register("upcase", processor)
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
	fmt.Println(string(out)) // "HELLO"
}
