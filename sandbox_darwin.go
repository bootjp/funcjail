//go:build darwin

package sandbox

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"text/template"

	"golang.org/x/sys/unix"
)

// macOS用のサンドボックスプロファイル (Scheme形式)
// deny default の上で、Goランタイムに必要な最低限の読み取りと自プロセス実行のみを許可。
const sandboxProfileTemplate = `
(version 1)
(deny default)

;; ネットワークを遮断
(deny network*)

;; /dev 出力のみ許可
(allow file-write* (literal "/dev/stdout")
    (literal "/dev/stderr")
    (literal "/dev/null")
    (literal "/dev/zero")
    (literal "/dev/urandom"))

;; Go ランタイムと自身の実行に必要な読み取り/実行のみ許可
(allow file-read* (literal "{{.ExePath}}"))
(allow file-read* (subpath "/System"))
(allow file-read* (subpath "/usr"))
(allow file-read-metadata (subpath "/"))

;; 自プロセスのみ実行可
(allow process-exec (literal "{{.ExePath}}"))

;; シグナル送信の許可 (プロセス終了処理用)
(allow signal (target self))
`

// Run の実装（macOS用）
func (s *Sandbox) Run(name string, input []byte) ([]byte, error) {
	selfExe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("failed to get executable: %v", err)
	}

	// プロファイルの作成
	var profileBuf bytes.Buffer
	tmpl := template.Must(template.New("profile").Parse(sandboxProfileTemplate))
	if err := tmpl.Execute(&profileBuf, map[string]string{"ExePath": selfExe}); err != nil {
		return nil, fmt.Errorf("failed to create profile: %v", err)
	}

	// sandbox-exec の存在を確認
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		return nil, fmt.Errorf("sandbox-exec not found: %v", err)
	}

	// sandbox-exec コマンド経由で自身を実行
	// コマンド: sandbox-exec -p "(profile)" /path/to/myself
	cmd := exec.Command("sandbox-exec", "-p", profileBuf.String(), selfExe)

	// 環境変数を引き継ぎつつ、ワーカーフラグをセット
	envExtras := map[string]string{
		"SANDBOX_WORKER": "1",
		"SANDBOX_FUNC":   name,
	}
	if s.config.MemoryLimitBytes > 0 {
		envExtras["SANDBOX_MEM"] = fmt.Sprintf("%d", s.config.MemoryLimitBytes)
	}
	if s.config.MaxProcesses > 0 {
		envExtras["SANDBOX_MAXPROC"] = fmt.Sprintf("%d", s.config.MaxProcesses)
	}
	cmd.Env = minimalEnv(envExtras)

	stdin, _ := cmd.StdinPipe()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox start error: %v", err)
	}

	// 入力送信
	go func() {
		defer stdin.Close()
		if _, err := stdin.Write(input); err != nil {
			// Propagate write errors via cmd.Wait stderr; just close.
			return
		}
	}()

	if err := cmd.Wait(); err != nil {
		// sandbox-exec によって強制終了された場合もエラーになります
		return nil, fmt.Errorf("execution error: %v, stderr: %s", err, stderr.String())
	}

	return stdout.Bytes(), nil
}

// ワーカーの実装（macOS用）
func runWorker() {
	// macOSでは chroot を行うには root 権限が必要なため、
	// ここでは chroot をスキップし、sandbox-exec による制限のみに依存します。

	applyLimitsFromEnv()

	funcName := os.Getenv("SANDBOX_FUNC")
	fn, ok := getFunc(funcName)
	if !ok {
		fatal(fmt.Errorf("function not found: %s", funcName))
	}

	inputData, err := io.ReadAll(os.Stdin)
	if err != nil {
		fatal(err)
	}

	outputData, err := fn(inputData)
	if err != nil {
		fatal(err)
	}

	_, _ = os.Stdout.Write(outputData)
	os.Exit(0)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "Sandbox Error: %v\n", err)
	os.Exit(1)
}

func minimalEnv(extra map[string]string) []string {
	env := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/tmp",
		"LANG=C",
	}
	for k, v := range extra {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	return env
}

func applyLimitsFromEnv() {
	if m := os.Getenv("SANDBOX_MEM"); m != "" {
		if v, err := strconv.ParseUint(m, 10, 64); err == nil && v > 0 {
			lim := unix.Rlimit{Cur: v, Max: v}
			_ = unix.Setrlimit(unix.RLIMIT_AS, &lim)
			_ = unix.Setrlimit(unix.RLIMIT_DATA, &lim)
			_ = unix.Setrlimit(unix.RLIMIT_RSS, &lim)
		}
	}
	if p := os.Getenv("SANDBOX_MAXPROC"); p != "" {
		if v, err := strconv.ParseUint(p, 10, 64); err == nil && v > 0 {
			lim := unix.Rlimit{Cur: v, Max: v}
			_ = unix.Setrlimit(unix.RLIMIT_NPROC, &lim)
		}
	}
}
