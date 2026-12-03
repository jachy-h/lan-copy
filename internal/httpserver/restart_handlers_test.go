package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRestartEndpointIsLocalAndIdempotent(t *testing.T) {
	app, err := newServer(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	handler := app.routes()

	remote := httptest.NewRequest(http.MethodPost, "/api/restart", strings.NewReader(`{"token":"12345678"}`))
	remote.RemoteAddr = "192.0.2.42:12345"
	remote.Header.Set("X-Lan-Copy-Action", "restart")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, remote)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("remote status=%d", recorder.Code)
	}

	request := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/restart", strings.NewReader(`{"token":"`+token+`"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Host = "localhost"
		req.Header.Set("X-Lan-Copy-Action", "restart")
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		return result
	}
	first := request("abcdefgh")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	if app.RestartToken() != "abcdefgh" {
		t.Fatalf("token=%q", app.RestartToken())
	}
	select {
	case token := <-app.restartRequested:
		if token != "abcdefgh" {
			t.Fatalf("signalled token=%q", token)
		}
	default:
		t.Fatal("restart was not signalled")
	}
	duplicate := request("abcdefgh")
	if duplicate.Code != http.StatusAccepted {
		t.Fatalf("duplicate status=%d body=%s", duplicate.Code, duplicate.Body.String())
	}
	other := request("different")
	if other.Code != http.StatusConflict {
		t.Fatalf("other status=%d body=%s", other.Code, other.Body.String())
	}
}

func TestRestartEndpointRefusesTransfers(t *testing.T) {
	app, err := newServer(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !app.transfers.begin(transferUpload) {
		t.Fatal("failed to register transfer")
	}
	req := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/restart", strings.NewReader(body))
		request.RemoteAddr = "127.0.0.1:12345"
		request.Host = "localhost"
		request.Header.Set("X-Lan-Copy-Action", "restart")
		result := httptest.NewRecorder()
		app.routes().ServeHTTP(result, request)
		return result
	}
	unconfirmed := req(`{"token":"abcdefgh"}`)
	if unconfirmed.Code != http.StatusConflict {
		t.Fatalf("unconfirmed status=%d body=%s", unconfirmed.Code, unconfirmed.Body.String())
	}
	var warning struct {
		Uploads              int  `json:"uploads"`
		Downloads            int  `json:"downloads"`
		RequiresConfirmation bool `json:"requiresConfirmation"`
	}
	if err := json.Unmarshal(unconfirmed.Body.Bytes(), &warning); err != nil {
		t.Fatal(err)
	}
	if warning.Uploads != 1 || !warning.RequiresConfirmation {
		t.Fatalf("warning=%+v", warning)
	}
	confirmed := req(`{"token":"abcdefgh","confirmation":"强制关闭"}`)
	if confirmed.Code != http.StatusAccepted {
		t.Fatalf("confirmed status=%d body=%s", confirmed.Code, confirmed.Body.String())
	}
}

func TestAppInfoIncludesRestartID(t *testing.T) {
	t.Setenv("LAN_COPY_RESTART_ID", "restart-id")
	app, err := newServer(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/app", nil)
	request.RemoteAddr = "127.0.0.1:12345"
	result := httptest.NewRecorder()
	app.routes().ServeHTTP(result, request)
	var info struct {
		RestartID string `json:"restartID"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.RestartID != "restart-id" {
		t.Fatalf("restartID=%q", info.RestartID)
	}
}
