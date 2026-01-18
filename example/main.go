package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/bootjp/go-sandbox"
)

// 処理関数の定義
func processor(data []byte) ([]byte, error) {
	s := string(data)

	// 悪意のある動作テスト: ファイル読み込みを試みる
	if _, err := os.ReadFile("/etc/passwd"); err == nil {
		return nil, fmt.Errorf("SECURITY ALERT: Read /etc/passwd successfully!")
	}

	return []byte("Processed: " + strings.ToUpper(s)), nil
}

func init() {
	// 関数の登録は init で行うのがベスト
	sandbox.Register("my_proc", processor)
}

func main() {
	// 1. サンドボックスの初期化 (コンストラクタ)
	// もしこれが「ワーカープロセス」なら、内部で処理を実行してここでプログラムが終了します。
	// したがって、この行より下は「親プロセス」でしか実行されません。
	sb := sandbox.New(sandbox.Config{
		MemoryLimitBytes: 100 * 1024 * 1024,
	})

	fmt.Println("Parent process started.")

	// 2. 安全な実行
	input := []byte("hello sandbox")
	result, err := sb.Run("my_proc", input)

	if err != nil {
		log.Fatalf("Error: %v", err)
	}

	fmt.Printf("Result: %s\n", string(result))

}
