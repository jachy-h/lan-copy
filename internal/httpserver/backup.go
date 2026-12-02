package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lan-copy/internal/backup"
	"lan-copy/internal/filestore"
)

func (s *Server) registerBackup(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/backup", s.backupSettings)
	mux.HandleFunc("GET /api/settings/backup/{action}", s.backupSettings)
	mux.HandleFunc("DELETE /api/settings/backup/{action}", s.backupSettings)
	mux.HandleFunc("PUT /api/settings/backup/{action}", s.backupSettings)
	mux.HandleFunc("POST /api/settings/backup/{action}", s.backupSettings)
	mux.HandleFunc("GET /api/backup/v1/health", s.backupPeer)
	mux.HandleFunc("GET /api/backup/v1/runs/{id}", s.backupPeer)
	mux.Handle("PUT /api/backup/v1/runs/{id}", s.trackTransfer(transferUpload, http.HandlerFunc(s.backupPeer)))
	mux.HandleFunc("DELETE /api/backup/v1/runs/{id}", s.backupPeer)
	mux.Handle("PUT /api/backup/v1/runs/{id}/files/{index}", s.trackTransfer(transferUpload, http.HandlerFunc(s.backupPeer)))
	mux.Handle("POST /api/backup/v1/runs/{id}/commit", s.trackTransfer(transferUpload, http.HandlerFunc(s.backupPeer)))
}

func decodeBackup(w http.ResponseWriter, r *http.Request, target any, limit int64) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || ensureJSONEnd(d) != nil {
		return backup.ErrInvalid
	}
	return nil
}

func backupError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var netErr net.Error
	switch {
	case errors.As(err, &netErr) && netErr.Timeout():
		status = http.StatusRequestTimeout
	case errors.Is(err, backup.ErrInvalid), errors.Is(err, fs.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, backup.ErrAuth):
		status = http.StatusUnauthorized
	case errors.Is(err, filestore.ErrProtected), errors.Is(err, fs.ErrPermission):
		status = http.StatusForbidden
	case errors.Is(err, backup.ErrBusy), errors.Is(err, backup.ErrSendingDisabled), errors.Is(err, backup.ErrEnableReceiver),
		errors.Is(err, backup.ErrReceiverActive), errors.Is(err, backup.ErrVersionsChanged), errors.Is(err, fs.ErrExist):
		status = http.StatusConflict
	case errors.Is(err, backup.ErrIncomplete):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, backup.ErrCapacity), errors.Is(err, syscall.ENOSPC):
		status = http.StatusInsufficientStorage
	case errors.Is(err, backup.ErrMissing), errors.Is(err, fs.ErrNotExist):
		status = http.StatusNotFound
	}
	writeError(w, status, err.Error())
}

func (s *Server) backupSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !validActionRequest(r, "backup") {
		writeError(w, http.StatusForbidden, "请从 Lan Copy 页面操作备份设置")
		return
	}
	if s.backup == nil {
		writeError(w, http.StatusServiceUnavailable, "备份服务不可用")
		return
	}
	var err error
	switch r.Method + ":" + r.PathValue("action") {
	case "GET:":
	case "GET:versions":
		versions, listErr := s.backup.ReceivedVersions()
		if listErr != nil {
			backupError(w, listErr)
			return
		}
		writeJSON(w, http.StatusOK, versions)
		return
	case "DELETE:versions":
		var input struct {
			Version string   `json:"version"`
			All     []string `json:"all"`
		}
		if err = decodeBackup(w, r, &input, 16<<10); err == nil {
			err = s.backup.DeleteReceived(input.Version, input.All)
			// A deletion may hide one or more versions before a disk error.
			s.notifyFilesChanged()
		}
	case "PUT:receiver":
		var input struct {
			backup.Receiver
			Rotate bool `json:"rotate"`
		}
		if err = decodeBackup(w, r, &input, 16<<10); err == nil {
			err = s.backup.ConfigureReceiver(input.Receiver, input.Rotate)
			if err == nil {
				s.notifyFilesChanged()
			}
		}
	case "PUT:task":
		var input backup.Task
		if err = decodeBackup(w, r, &input, 16<<10); err == nil {
			err = s.backup.ConfigureTask(input)
		}
	case "POST:test":
		var input struct {
			Address string `json:"address"`
			Token   string `json:"token"`
		}
		if err = decodeBackup(w, r, &input, 16<<10); err == nil {
			err = s.backup.Test(r.Context(), input.Address, input.Token)
		}
	case "POST:run":
		err = s.backup.RunNow()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		backupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.backup.View())
}

func (s *Server) backupPeer(w http.ResponseWriter, r *http.Request) {
	if s.backup == nil {
		writeError(w, http.StatusServiceUnavailable, "备份服务不可用")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if err := s.backup.Probe(token); err != nil {
		backupError(w, err)
		return
	}
	id := r.PathValue("id")
	index := r.PathValue("index")
	var err error
	var result backup.BeginResult
	switch {
	case id == "":
		writeJSON(w, http.StatusOK, map[string]int{"protocol": backup.Protocol})
		return
	case r.Method == http.MethodGet:
		result.Version, err = s.backup.Version(token, id)
	case r.Method == http.MethodDelete:
		err = s.backup.Abort(token, id)
	case r.Method == http.MethodPost:
		result.Version, err = s.backup.Commit(token, id)
		if err == nil {
			s.notifyFilesChanged()
		}
	case index != "":
		i, parseErr := strconv.Atoi(index)
		if parseErr != nil {
			err = backup.ErrInvalid
		} else {
			// Bound a stalled request so it cannot retain the receiver lock indefinitely.
			controller := http.NewResponseController(w)
			seconds := s.uploadResources.Snapshot().IdleSeconds
			body := &backupIdleReader{response: controller, body: r.Body, timeout: time.Duration(seconds) * time.Second}
			defer controller.SetReadDeadline(time.Time{})
			err = s.backup.Upload(r.Context(), token, id, i, body)
		}
	default:
		var entries []backup.Entry
		controller := http.NewResponseController(w)
		body := &backupIdleReader{response: controller, body: r.Body, timeout: time.Duration(s.uploadResources.Snapshot().IdleSeconds) * time.Second}
		original := r.Body
		r.Body = body
		defer func() { r.Body = original; _ = controller.SetReadDeadline(time.Time{}) }()
		if err = decodeBackup(w, r, &entries, backup.MaxManifest); err == nil {
			result, err = s.backup.Begin(r.Context(), token, id, entries)
		}
	}
	if err != nil {
		backupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type backupIdleReader struct {
	response *http.ResponseController
	body     io.ReadCloser
	timeout  time.Duration
}

func (r *backupIdleReader) Read(p []byte) (int, error) {
	_ = r.response.SetReadDeadline(time.Now().Add(r.timeout))
	return r.body.Read(p)
}

func (r *backupIdleReader) Close() error { return r.body.Close() }
