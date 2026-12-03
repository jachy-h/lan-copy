//go:build windows

package desktop

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

func LaunchLogPath() (string, error) {
	if path := strings.TrimSpace(os.Getenv(backgroundLogEnv)); path != "" {
		return path, nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("无法确定日志目录: %w", err)
	}
	return filepath.Join(base, "LanCopy", "logs", "lancopy.log"), nil
}

func launchDetached(spec LaunchSpec) ([]string, error) {
	if err := os.MkdirAll(filepath.Dir(spec.LogPath), 0o755); err != nil {
		return nil, fmt.Errorf("无法创建日志目录: %w", err)
	}
	logFile, err := os.OpenFile(spec.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("无法打开日志文件: %w", err)
	}
	defer logFile.Close()

	command := exec.Command(spec.Executable, spec.Args...)
	command.Dir = spec.Dir
	command.Stdin = nil
	command.Stdout = logFile
	command.Stderr = logFile
	command.Env = withEnv(spec.Env, backgroundReadyEnv+"=")
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("无法在后台启动 Lan Copy: %w", err)
	}
	go func() { _ = command.Wait() }()

	if spec.HealthURL == "" {
		return nil, nil
	}
	if err := waitForHealth(spec.HealthURL, spec.Timeout); err != nil {
		_ = command.Process.Kill()
		return nil, fmt.Errorf("Lan Copy 未在 %s 内完成启动（日志: %s）\n%s", spec.Timeout, spec.LogPath, tailText(spec.LogPath, backgroundTailLines))
	}
	return nil, nil
}

func waitForHealth(address string, timeout time.Duration) error {
	client := &http.Client{
		Timeout:   500 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		response, err := client.Get(address + "/healthz")
		if err == nil {
			ok := response.StatusCode == http.StatusOK && response.Header.Get("X-Lan-Copy-Service") == "lan-copy"
			_ = response.Body.Close()
			if ok {
				return nil
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("health check timed out")
}

func withEnv(base []string, extra ...string) []string {
	if base == nil {
		base = os.Environ()
	}
	keys := make(map[string]struct{}, len(extra))
	for _, entry := range extra {
		if name, _, found := strings.Cut(entry, "="); found {
			keys[name] = struct{}{}
		}
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := keys[name]; replaced {
			continue
		}
		out = append(out, entry)
	}
	return append(out, extra...)
}
