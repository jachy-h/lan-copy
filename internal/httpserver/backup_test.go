package httpserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lan-copy/internal/backup"
	"lan-copy/internal/filestore"
)

func TestBackupHTTPRecoveryAndProtection(t *testing.T) {
	makePeer := func(name string) (*Server, *httptest.Server) {
		t.Helper()
		app, err := newServer(filepath.Join(t.TempDir(), name), 1<<30)
		if err != nil {
			t.Fatal(err)
		}
		app.backup, err = backup.New(app.files, app.uploadResources, app.dataDir)
		if err != nil {
			t.Fatal(err)
		}
		handler := app.Handler()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = "192.0.2.15:54321"
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(func() { server.Close(); app.backup.Close() })
		return app, server
	}
	a, sender := makePeer("A")
	b, target := makePeer("B")
	call := func(server, method, path, token string, data any, want int) []byte {
		t.Helper()
		var body io.Reader
		if data != nil {
			if raw, ok := data.(string); ok {
				body = bytes.NewBufferString(raw)
			} else {
				encoded, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				body = bytes.NewReader(encoded)
			}
		}
		req, err := http.NewRequest(method, server+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Lan-Copy-Action", "backup")
		req.Header.Set("Origin", server)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		content, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want {
			t.Fatalf("%s %s: got %d %s, want %d (read: %v)", method, path, response.StatusCode, content, want, err)
		}
		return content
	}
	save := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.dir, filepath.FromSlash(name)), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(a.dir, "source", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(b.dir, "archives"), 0755); err != nil {
		t.Fatal(err)
	}
	save("source/keep.txt", "keep")
	save("source/edit.txt", "first")
	save("source/delete.txt", "before deletion")
	save("source/move.txt", "before move")
	const settings = "/api/settings/backup"
	const root = "archives/hostA"
	const versionSettings = settings + "/versions"
	call(target.URL, "PUT", settings+"/receiver", "", backup.Receiver{Path: root, Keep: 7}, 409)
	if _, err := os.Stat(filepath.Join(b.dir, filepath.FromSlash(root))); !os.IsNotExist(err) {
		t.Fatalf("disabled receiver created a directory: %v", err)
	}
	if r := b.backup.View().Receiver; r.Path != "" || r.Token != "" {
		t.Fatalf("disabled receiver created a configuration: %+v", r)
	}
	call(target.URL, "PUT", settings+"/receiver", "", backup.Receiver{Path: root, Keep: 7, Enabled: true}, 200)
	var view backup.View
	if err := json.Unmarshal(call(target.URL, "GET", settings, "", nil, 200), &view); err != nil {
		t.Fatal(err)
	}
	token := view.Receiver.Token
	if token == "" {
		t.Fatal("LAN settings did not return the receiver token")
	}
	for _, headers := range []map[string]string{
		{},
		{"X-Lan-Copy-Action": "backup", "Origin": "http://cross-site.test"},
		{"X-Lan-Copy-Action": "backup", "Sec-Fetch-Site": "cross-site"},
	} {
		req := httptest.NewRequest(http.MethodGet, target.URL+settings, nil)
		req.RemoteAddr = "192.0.2.15:54321"
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		res := httptest.NewRecorder()
		b.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusForbidden || bytes.Contains(res.Body.Bytes(), []byte(token)) || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected unauthorized settings response: %d %s", res.Code, res.Body)
		}
	}
	call(target.URL, "PUT", settings+"/receiver", "", map[string]any{"path": root, "keep": 7, "enabled": true, "rotate": true}, 200)
	call(target.URL, "GET", "/api/backup/v1/health", token, nil, 401)
	token = b.backup.View().Receiver.Token
	const api = "/api/backup/v1"
	call(target.URL, "GET", api+"/health", "wrong", nil, 401)
	task := backup.Task{Source: "source", Address: target.URL, Token: token, Time: "02:00", Zone: "Asia/Shanghai"}
	call(sender.URL, "POST", settings+"/test", "", map[string]string{"address": task.Address, "token": task.Token}, 200)
	call(sender.URL, "PUT", settings+"/task", "", task, 200)
	call(sender.URL, "POST", settings+"/run", "", nil, 409)
	task.Enabled = true
	call(sender.URL, "PUT", settings+"/task", "", task, 200)
	if content := call(sender.URL, "GET", settings, "", nil, 200); bytes.Contains(content, []byte(token)) {
		t.Fatal("sender settings returned its saved token")
	}

	run := func(wantFiles int) {
		t.Helper()
		call(sender.URL, "POST", settings+"/run", "", nil, 200)
		deadline := time.Now().Add(10 * time.Second)
		for a.backup.View().Running && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		view := a.backup.View()
		if view.Running || view.Status.Error != "" || view.Status.Uploaded != wantFiles {
			t.Fatalf("unexpected run status: %+v", view.Status)
		}
	}
	versions := func() []string {
		t.Helper()
		entries, err := b.files.ListDirectory(t.Context(), root, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			if !entry.Directory || !entry.Protected {
				t.Fatalf("invalid published entry: %+v", entry)
			}
			names = append(names, entry.Name)
		}
		return names
	}
	run(4)
	first := versions()[0]
	save("source/edit.txt", "second")
	if err := os.Remove(filepath.Join(a.dir, "source", "delete.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a.dir, "source", "move.txt"), filepath.Join(a.dir, "source", "moved.txt")); err != nil {
		t.Fatal(err)
	}
	run(2)
	visible := versions()
	if len(visible) != 2 || visible[0] != first {
		t.Fatalf("unexpected versions: %v", visible)
	}
	firstFile := root + "/" + first + "/delete.txt"
	if actual := call(target.URL, "GET", "/files/"+url.PathEscape(firstFile), "", nil, 200); string(actual) != "before deletion" {
		t.Fatalf("restore: %q", actual)
	}
	second := root + "/" + visible[1]
	call(target.URL, "GET", "/files/"+url.PathEscape(second+"/delete.txt"), "", nil, 404)
	if actual := call(target.URL, "GET", "/files/"+url.PathEscape(second+"/moved.txt"), "", nil, 200); string(actual) != "before move" {
		t.Fatalf("moved file: %q", actual)
	}

	for _, input := range []struct{ action, path, destination, name string }{
		{"delete", "archives", "", ""}, {"mkdir", second, "", "nope"},
		{"move", "archives", root, ""}, {"rename", root, "archives", "nope"},
	} {
		call(target.URL, "POST", "/api/filesystem/"+input.action, "", filestore.Mutation{Path: input.path, Destination: input.destination, Name: input.name, Recursive: true}, 403)
	}
	call(target.URL, "DELETE", "/api/files/"+url.PathEscape(firstFile), "", nil, 403)
	call(target.URL, "POST", "/api/upload-tree/preflight?path="+root, "", map[string]any{"entries": []filestore.TreeEntry{{Path: "new.txt"}}}, 403)
	call(target.URL, "POST", "/api/upload-tree/preflight?path=", "", map[string]any{"entries": []filestore.TreeEntry{{Path: "archives", Directory: true}}}, 403)

	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	endpoint := api + "/runs/" + id
	hash := sha256.Sum256([]byte("complete"))
	manifest := []backup.Entry{{Path: "sample.txt", Size: 8, Modified: time.Now().UTC(), Digest: hex.EncodeToString(hash[:])}}
	excess := slices.Clone(manifest)
	excess[0].Size = 2 << 40
	call(target.URL, "PUT", endpoint, token, excess, 507)
	if !slices.Equal(visible, versions()) {
		t.Fatal("rejected manifest changed published versions")
	}
	call(target.URL, "PUT", endpoint, token, manifest, 200)
	call(target.URL, "PUT", endpoint+"/files/0", token, "in", 422)
	call(target.URL, "POST", endpoint+"/commit", token, nil, 422)
	if !slices.Equal(visible, versions()) {
		t.Fatal("incomplete stage was visible")
	}

	target.Close()
	b.backup.Close()
	restored, err := backup.New(b.files, b.uploadResources, b.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	b.backup = restored
	t.Cleanup(restored.Close)
	target = httptest.NewServer(b.Handler())
	restarted := target
	t.Cleanup(restarted.Close)
	call(target.URL, "POST", endpoint+"/commit", token, nil, 404)
	call(target.URL, "PUT", endpoint, token, manifest, 200)
	call(target.URL, "PUT", endpoint+"/files/0", token, "complete", 200)
	firstCommit := call(target.URL, "POST", endpoint+"/commit", token, nil, 200)
	secondCommit := call(target.URL, "POST", endpoint+"/commit", token, nil, 200)
	if !bytes.Equal(firstCommit, secondCommit) || len(versions()) != 3 {
		t.Fatalf("repeated commit changed outcome: %s / %s", firstCommit, secondCommit)
	}
	call(target.URL, "PUT", settings+"/receiver", "", backup.Receiver{Path: root, Keep: 2, Enabled: false}, 200)
	if actual := versions(); len(actual) != 2 || actual[0] == first {
		t.Fatalf("retention failed: %v", actual)
	}
	call(target.URL, "GET", api+"/health", token, nil, 401)
	call(target.URL, "POST", "/api/filesystem/delete", "", filestore.Mutation{Path: root, Recursive: true}, 403)

	listing := call(target.URL, "GET", "/api/filesystem?path="+root+"&q=sample", "", nil, 200)
	var result struct {
		Protected bool
		Entries   []filestore.Entry
	}
	if err := json.Unmarshal(listing, &result); err != nil || !result.Protected || len(result.Entries) != 1 || !result.Entries[0].Protected {
		t.Fatalf("protected directory metadata: %s", listing)
	}
	call(target.URL, "GET", "/files/"+url.PathEscape(result.Entries[0].Path), "", nil, 200)
	call(target.URL, "PUT", endpoint, token, manifest, 401)
	call(target.URL, "PUT", settings+"/receiver", "", backup.Receiver{Path: root, Keep: 2, Enabled: true}, 200)
	call(target.URL, "GET", api+"/health", token, nil, 200)
	task.Address = target.URL
	call(sender.URL, "PUT", settings+"/task", "", task, 200)
	run(3)

	listVersions := func() backup.ReceivedVersions {
		t.Helper()
		var list backup.ReceivedVersions
		if err := json.Unmarshal(call(target.URL, "GET", versionSettings, "", nil, 200), &list); err != nil {
			t.Fatal(err)
		}
		return list
	}
	list := listVersions()
	if len(list.Versions) != 2 || !list.Receiving {
		t.Fatalf("unexpected managed versions: %+v", list)
	}
	current := list.Versions[0].Name
	all := []string{current, list.Versions[1].Name}
	call(target.URL, "DELETE", versionSettings, "", map[string]any{"all": all}, 409)
	call(target.URL, "DELETE", versionSettings, "", map[string]string{"version": "../archives"}, 404)

	req := httptest.NewRequest(http.MethodDelete, target.URL+versionSettings, bytes.NewBufferString(`{"version":"`+current+`"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	b.Handler().ServeHTTP(res, req)
	if res.Code != 403 {
		t.Fatalf("receiving token authorized management: %d", res.Code)
	}

	const pendingID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	call(target.URL, "PUT", api+"/runs/"+pendingID, token, manifest, 200)
	call(target.URL, "DELETE", versionSettings, "", map[string]string{"version": current}, 409)
	call(target.URL, "DELETE", api+"/runs/"+pendingID, token, nil, 200)
	call(target.URL, "DELETE", versionSettings, "", map[string]string{"version": current}, 200)

	foreignDir := filepath.Join(b.dir, filepath.FromSlash(root), "manual-folder")
	if err := os.Mkdir(foreignDir, 0755); err != nil {
		t.Fatal(err)
	}
	call(target.URL, "PUT", settings+"/receiver", "", backup.Receiver{Path: root, Keep: 2}, 200)
	call(target.URL, "PUT", settings+"/receiver", "", map[string]any{"path": root, "keep": 2, "enabled": false, "rotate": true}, 409)
	call(target.URL, "DELETE", versionSettings, "", map[string]any{"all": all}, 409)
	list = listVersions()
	if list.Receiving || len(list.Versions) != 1 || list.Versions[0].Name != all[1] {
		t.Fatalf("stale confirmation changed published versions: %+v", list)
	}
	call(target.URL, "DELETE", versionSettings, "", map[string]any{"all": all[1:]}, 200)
	if list = listVersions(); len(list.Versions) != 0 {
		t.Fatalf("bulk delete left managed versions: %+v", list)
	}
	if _, err := os.Stat(foreignDir); err != nil {
		t.Fatal(err)
	}
	if protected, _ := b.files.Protection(root); !protected || b.backup.View().Receiver.Token != token {
		t.Fatal("bulk deletion did not preserve protection and the receiving token")
	}
}
