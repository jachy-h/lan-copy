package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVersionPlainOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	handled, code := Run([]string{"--version"}, Options{Version: "1.2.3-build4", Stdout: &out, Stderr: &errOut, Getenv: func(string) string { return "" }})
	if !handled || code != 0 || out.String() != "1.2.3-build4\n" {
		t.Fatalf("handled=%v code=%d out=%q err=%q", handled, code, out.String(), errOut.String())
	}
}

func TestHelpHidesAdvancedFlags(t *testing.T) {
	var out bytes.Buffer
	handled, code := Run([]string{"help"}, Options{Version: "dev", Stdout: &out, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
	if !handled || code != 0 {
		t.Fatalf("handled=%v code=%d", handled, code)
	}
	if !strings.Contains(out.String(), "start") || strings.Contains(out.String(), "-max-gb") {
		t.Fatalf("root help did not hide advanced flags:\n%s", out.String())
	}
	out.Reset()
	_, code = Run([]string{"help", "flags"}, Options{Version: "dev", Stdout: &out, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
	if code != 0 || !strings.Contains(out.String(), "-max-gb") {
		t.Fatalf("advanced help code=%d out=%s", code, out.String())
	}
}

func TestUnknownCommandFails(t *testing.T) {
	handled, code := Run([]string{"unknown"}, Options{Version: "dev", Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
	if !handled || code == 0 {
		t.Fatalf("handled=%v code=%d", handled, code)
	}
}

func TestStopNotRunningSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()
	listen := strings.TrimPrefix(server.URL, "http://")
	var out bytes.Buffer
	_, code := Run([]string{"stop", "-listen", listen}, Options{Version: "dev", Stdout: &out, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
	if code != 0 || !strings.Contains(out.String(), "未运行") {
		t.Fatalf("code=%d out=%q", code, out.String())
	}
}

func TestRestartWaitsForNewInstance(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	var token atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			if !up.Load() {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("X-Lan-Copy-Service", "lan-copy")
			_, _ = w.Write([]byte("ok\n"))
		case "/api/restart":
			if r.Header.Get("X-Lan-Copy-Action") != "restart" {
				t.Errorf("action header = %q", r.Header.Get("X-Lan-Copy-Action"))
			}
			var body struct {
				Token string `json:"token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Token) != 32 {
				t.Errorf("token = %q", body.Token)
			}
			token.Store(body.Token)
			up.Store(false)
			time.AfterFunc(80*time.Millisecond, func() { up.Store(true) })
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"status":"restarting","uploads":0,"downloads":0}`))
		case "/api/app":
			value, _ := token.Load().(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.2.3", "os": "test", "arch": "test", "restartID": value})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	listen := strings.TrimPrefix(server.URL, "http://")
	var out bytes.Buffer
	handled, code := Run([]string{"restart", "-listen", listen, "-timeout", "3s"}, Options{Version: "dev", Stdout: &out, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
	if !handled || code != 0 || !strings.Contains(out.String(), "已重启") {
		t.Fatalf("handled=%v code=%d out=%q", handled, code, out.String())
	}
}

func TestControlFlagsRejectPositionalArguments(t *testing.T) {
	var errOut bytes.Buffer
	_, code := Run([]string{"stop", "extra"}, Options{Version: "dev", Stdout: &bytes.Buffer{}, Stderr: &errOut, Getenv: func(string) string { return "" }})
	if code == 0 || !strings.Contains(errOut.String(), "位置参数") {
		t.Fatalf("code=%d err=%q", code, errOut.String())
	}
}

func TestLegacyLaunchIsNotHandled(t *testing.T) {
	for _, args := range [][]string{nil, {"-listen", ":9000"}, {"--autostart", "-dir", "shared"}} {
		handled, code := Run(args, Options{Version: "dev", Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
		if handled || code != 0 {
			t.Fatalf("args=%v handled=%v code=%d", args, handled, code)
		}
	}
}
