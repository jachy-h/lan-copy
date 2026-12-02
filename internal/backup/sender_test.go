package backup

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"lan-copy/internal/filestore"
)

func TestBackupScheduleAndPendingRecovery(t *testing.T) {
	task := Task{Time: "02:00", Zone: "Asia/Shanghai", Enabled: true}
	now := time.Date(2026, 11, 26, 1, 59, 0, 0, time.FixedZone("CST", 8*3600))
	slot, next := schedule(task, now)
	if slot != "2026-11-25" || !next.Equal(now.Add(time.Minute)) {
		t.Fatalf("before schedule: %q / %v", slot, next)
	}
	slot, next = schedule(task, now.Add(2*time.Minute))
	if slot != "2026-11-26" || !next.Equal(now.Add(24*time.Hour+time.Minute)) {
		t.Fatalf("after schedule: %q / %v", slot, next)
	}

	// A saved its run ID and B published, but A restarted before recording success.
	var statusQueries atomic.Int32
	queryStarted := make(chan struct{})
	allowResponse := make(chan struct{})
	const previousRun = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/backup/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]int{"protocol": Protocol})
		case "GET /api/backup/v1/runs/" + previousRun:
			if statusQueries.Add(1) == 1 {
				close(queryStarted)
			}
			select {
			case <-allowResponse:
			case <-r.Context().Done():
				return
			}
			_ = json.NewEncoder(w).Encode(BeginResult{Version: "completed"})
		default:
			t.Errorf("unexpected request after a confirmed commit: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer peer.Close()
	data := t.TempDir()
	shared := t.TempDir()
	task.Address, task.Token = peer.URL, "secret"
	due, _ := schedule(task, time.Now())
	diskState := settings{Task: task, Status: Status{Pending: previousRun, LastSlot: due}}
	raw, err := json.Marshal(diskState)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "backup.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	service, err := New(filestore.New(shared, data), filestore.NewResources(filestore.DefaultResourceConfig), data)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	service.tick()
	select {
	case <-queryStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("scheduled recovery did not begin")
	}
	err = service.RunNow()
	close(allowResponse)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("manual trigger during recovery: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for service.View().Running && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	view := service.View()
	if view.Status.LastSuccess == nil || view.Status.Pending != "" || statusQueries.Load() != 1 {
		t.Fatalf("did not recover completed backup: %+v, status queries %d", view.Status, statusQueries.Load())
	}
	service.tick()
	if service.View().Running {
		t.Fatal("already handled daily slot ran twice")
	}
	service.mu.Lock()
	service.state.Task.Enabled = false
	service.state.Status.LastSlot = "2000-01-01"
	service.mu.Unlock()
	service.tick()
	if service.View().Running || statusQueries.Load() != 1 {
		t.Fatal("disabled sender ran a missed slot")
	}
	if err := service.RunNow(); !errors.Is(err, ErrSendingDisabled) {
		t.Fatalf("disabled sender accepted a manual run: %v", err)
	}
}
