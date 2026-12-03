package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lan-copy/internal/plugin"
)

func TestPluginSettingsEndpoint(t *testing.T) {
	app, err := newServer(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	handler := app.routes()
	get := httptest.NewRequest(http.MethodGet, "/api/settings/plugins", nil)
	get.RemoteAddr = "127.0.0.1:12345"
	getResult := httptest.NewRecorder()
	handler.ServeHTTP(getResult, get)
	if getResult.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", getResult.Code, getResult.Body.String())
	}
	var initial struct {
		Config    plugin.Settings `json:"config"`
		Effective plugin.Settings `json:"effective"`
		Editable  bool            `json:"editable"`
	}
	if err := json.Unmarshal(getResult.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Config.NetworkMode != "loopback" || initial.Config.Network != "plugin-network" || !initial.Editable {
		t.Fatalf("initial=%+v", initial)
	}

	remote := httptest.NewRequest(http.MethodPut, "/api/settings/plugins", strings.NewReader(`{"networkMode":"container","network":"lan-copy-plugins","apiBaseURL":""}`))
	remote.RemoteAddr = "192.0.2.1:1"
	remote.Header.Set("X-Lan-Copy-Action", "plugins")
	remoteResult := httptest.NewRecorder()
	handler.ServeHTTP(remoteResult, remote)
	if remoteResult.Code != http.StatusForbidden {
		t.Fatalf("remote status=%d", remoteResult.Code)
	}

	put := httptest.NewRequest(http.MethodPut, "/api/settings/plugins", strings.NewReader(`{"networkMode":"container","network":"lan-copy-plugins","apiBaseURL":"http://192.168.1.2:8080"}`))
	put.RemoteAddr = "127.0.0.1:12345"
	put.Header.Set("X-Lan-Copy-Action", "plugins")
	putResult := httptest.NewRecorder()
	handler.ServeHTTP(putResult, put)
	if putResult.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", putResult.Code, putResult.Body.String())
	}
	var saved struct {
		Config         plugin.Settings `json:"config"`
		Effective      plugin.Settings `json:"effective"`
		PendingRestart bool            `json:"pendingRestart"`
	}
	if err := json.Unmarshal(putResult.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Config.Network != "lan-copy-plugins" || !saved.PendingRestart {
		t.Fatalf("saved=%+v", saved)
	}
	if saved.Effective.NetworkMode != "loopback" {
		t.Fatalf("effective changed before restart: %+v", saved.Effective)
	}

	invalid := httptest.NewRequest(http.MethodPut, "/api/settings/plugins", strings.NewReader(`{"networkMode":"host","network":"x","apiBaseURL":""}`))
	invalid.RemoteAddr = "127.0.0.1:12345"
	invalid.Header.Set("X-Lan-Copy-Action", "plugins")
	invalidResult := httptest.NewRecorder()
	handler.ServeHTTP(invalidResult, invalid)
	if invalidResult.Code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d", invalidResult.Code)
	}
}
