package main

import (
	"fmt"
	"log"
	"strings"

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
		MemoryLimitBytes: 128 << 20, // 128 MiB
		MaxProcesses:     64,
	})
	out, err := sb.Run("upcase", []byte("hello"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out)) // "HELLO"
}
