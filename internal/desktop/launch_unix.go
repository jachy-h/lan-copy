//go:build !windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func LaunchLogPath() (string, error) {
	if path := strings.TrimSpace(os.Getenv(backgroundLogEnv)); path != "" {
		return path, nil
	}
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("无法确定日志目录: %w", err)
		}
		return filepath.Join(home, "Library", "Logs", "lancopy", "lancopy.log"), nil
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("无法确定日志目录: %w", err)
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "lancopy", "lancopy.log"), nil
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
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("无法打开 %s: %w", os.DevNull, err)
	}
	defer devNull.Close()
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("无法创建就绪管道: %w", err)
	}
	defer readyRead.Close()

	command := exec.Command(spec.Executable, spec.Args...)
	command.Dir = spec.Dir
	command.Stdin = devNull
	command.Stdout = logFile
	command.Stderr = logFile
	command.Env = withEnv(spec.Env, backgroundReadyEnv+"=3")
	command.ExtraFiles = []*os.File{readyWrite}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		readyWrite.Close()
		return nil, fmt.Errorf("无法在后台启动 Lan Copy: %w", err)
	}
	readyWrite.Close()
	go func() { _ = command.Wait() }()

	lines, timedOut := readReadyLines(readyRead, spec.Timeout)
	if timedOut {
		_ = command.Process.Kill()
		return nil, fmt.Errorf("Lan Copy 未在 %s 内完成启动（日志: %s）\n%s", spec.Timeout, spec.LogPath, tailText(spec.LogPath, backgroundTailLines))
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("Lan Copy 启动失败（日志: %s）\n%s", spec.LogPath, tailText(spec.LogPath, backgroundTailLines))
	}
	return lines, nil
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
