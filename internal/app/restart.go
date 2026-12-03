package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lan-copy/internal/desktop"
)

// restartProcess launches the same executable, arguments and working directory
// after the old instance released its listener and components.
func restartProcess(token, listenAddress string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位当前程序: %w", err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return fmt.Errorf("无法定位当前程序: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("无法读取工作目录: %w", err)
	}
	healthURL, err := instanceURL(listenAddress)
	if err != nil {
		return err
	}
	logPath, err := desktop.LaunchLogPath()
	if err != nil {
		return err
	}
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "LAN_COPY_READY_FD", "LAN_COPY_UPDATE_ID", "LAN_COPY_RESTART_ID":
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "LAN_COPY_RESTART_ID="+token)
	_, err = desktop.LaunchDetached(desktop.LaunchSpec{
		Executable: executable,
		Args:       append([]string(nil), os.Args[1:]...),
		Dir:        cwd,
		Env:        env,
		LogPath:    logPath,
		HealthURL:  healthURL,
		Timeout:    20 * time.Second,
	})
	return err
}
