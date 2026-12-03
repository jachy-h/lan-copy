package desktop

import (
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	backgroundChildArg     = "--internal-background"
	backgroundReadyEnv     = "LAN_COPY_READY_FD"
	backgroundLogEnv       = "LAN_COPY_LOG_FILE"
	backgroundLogMaxBytes  = 8 << 20
	backgroundStartTimeout = 15 * time.Second
	backgroundTailLines    = 20
	backgroundTailBytes    = 64 << 10
)

// IsBackgroundChild strips the internal flag and reports whether this process
// was started as a detached server. It must run before flag parsing. The flag
// may be followed by the normal server arguments when `lancopy start` is used.
func IsBackgroundChild() bool {
	if len(os.Args) < 2 || os.Args[1] != backgroundChildArg {
		return false
	}
	os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
	return true
}

// BackgroundArgs adds the internal marker without changing the server flags.
func BackgroundArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	out = append(out, backgroundChildArg)
	return append(out, args...)
}

// ReadyWriter returns the pipe the background parent uses to receive startup
// lines. It is nil for every other launch, so foreground output is unchanged.
func ReadyWriter() io.WriteCloser {
	return readyWriterFor(os.Getenv(backgroundReadyEnv))
}

func readyWriterFor(value string) io.WriteCloser {
	if value == "" {
		return nil
	}
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 {
		return nil
	}
	return os.NewFile(uintptr(fd), "lan-copy-ready")
}

func splitReadyLines(output string) []string {
	lines := make([]string, 0, 6)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func rotateLog(path string, maxBytes int64) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Size() < maxBytes {
		return nil
	}
	return os.Rename(path, path+".1")
}

func tailText(path string, count int) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	offset := info.Size() - backgroundTailBytes
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, "\n")
}

func readReadyLines(reader io.Reader, timeout time.Duration) ([]string, bool) {
	results := make(chan []string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		results <- splitReadyLines(string(data))
	}()
	select {
	case lines := <-results:
		return lines, false
	case <-time.After(timeout):
		return nil, true
	}
}
