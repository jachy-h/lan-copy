package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"lan-copy/internal/filestore"
)

var errChanged = errors.New("备份期间源目录发生变化")
var errIncompatible = errors.New("目标不支持当前备份协议，两端需要 Lan Copy v0.17.0 或更新版本")

type remoteError struct {
	status  int
	message string
}

func (e *remoteError) Error() string {
	return fmt.Sprintf("接收端（HTTP %d）：%s", e.status, e.message)
}

func shouldRetry(err error) bool {
	var remote *remoteError
	if errors.As(err, &remote) {
		return remote.status == http.StatusRequestTimeout || remote.status == http.StatusConflict || remote.status == http.StatusNotFound || remote.status == http.StatusTooManyRequests || remote.status == http.StatusBadGateway || remote.status == http.StatusServiceUnavailable || remote.status == http.StatusGatewayTimeout
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func origin(address string) (string, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") {
		return "", ErrInvalid
	}
	if u.Scheme == "http" && u.Port() == "" {
		return "", ErrInvalid
	}
	u.Path = ""
	return u.String(), nil
}

func (s *Service) ConfigureTask(input Task) error {
	address, err := origin(input.Address)
	if err != nil {
		return err
	}
	input.Address = address
	if _, err := time.Parse("15:04", input.Time); err != nil || len(input.Time) != 5 || input.Zone == "" || input.Zone == "Local" {
		return ErrInvalid
	}
	if _, err := time.LoadLocation(input.Zone); err != nil {
		return ErrInvalid
	}
	if _, err := s.source(input.Source); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return ErrBusy
	}
	next := s.state
	if input.Token == "" && input.Address == next.Task.Address {
		input.Token = next.Task.Token
	}
	if input.Token == "" {
		return ErrInvalid
	}
	slot, _ := schedule(input, time.Now())
	if input.Source != next.Task.Source || input.Address != next.Task.Address || input.Token != next.Task.Token {
		next.Status = Status{}
	}
	if input.Time != next.Task.Time || input.Zone != next.Task.Zone || (input.Enabled && !next.Task.Enabled) || next.Status.LastSlot == "" {
		next.Status.LastSlot = slot
	}
	next.Task = input
	return s.storeLocked(next)
}

func (s *Service) Test(ctx context.Context, address, token string) error {
	base, err := origin(address)
	if err != nil {
		return err
	}
	if token == "" {
		s.mu.Lock()
		if base == s.state.Task.Address {
			token = s.state.Task.Token
		}
		s.mu.Unlock()
	}
	client := newPeer(Task{Address: base, Token: token})
	defer client.CloseIdleConnections()
	return client.probe(ctx)
}

func (s *Service) source(name string) (string, error) {
	for _, part := range strings.Split(name, "/") {
		if filestore.IsHiddenMetadata(part) {
			return "", ErrInvalid
		}
	}
	source, err := s.files.Path(name)
	if err != nil {
		return "", err
	}
	if protected, _ := s.files.Protection(name); protected {
		return "", filestore.ErrProtected
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrInvalid
	}
	return source, nil
}

// schedule returns the last due local date and the next future instant.
func schedule(task Task, now time.Time) (string, time.Time) {
	loc, err := time.LoadLocation(task.Zone)
	if err != nil {
		return "", time.Time{}
	}
	at, err := time.Parse("15:04", task.Time)
	if err != nil {
		return "", time.Time{}
	}
	now = now.In(loc)
	onDay := func(day time.Time) time.Time {
		y, m, d := day.Date()
		result := time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, loc)
		// During a spring gap, schedule the same wall minute after the jump.
		wall := result.Hour()*60 + result.Minute()
		target := at.Hour()*60 + at.Minute()
		if wall < target {
			result = result.Add(time.Duration(target-wall) * time.Minute)
		}
		return result
	}
	today := onDay(now)
	if now.Before(today) {
		return now.AddDate(0, 0, -1).Format(time.DateOnly), today
	}
	return now.Format(time.DateOnly), onDay(now.AddDate(0, 0, 1))
}

func (s *Service) RunNow() error { return s.launch(true) }

func (s *Service) launch(manual bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	if s.running {
		return ErrBusy
	}
	task := s.state.Task
	if task.Address == "" {
		return ErrInvalid
	}
	if !task.Enabled {
		if manual {
			return ErrSendingDisabled
		}
		return nil
	}
	now := time.Now()
	slot, _ := schedule(task, now)
	status := s.state.Status
	if !manual && slot <= status.LastSlot && (status.Pending == "" || status.Error != "") {
		return nil
	}
	recovering := status.Pending != ""
	if !recovering {
		status.Pending = randomID()
	}
	if slot > status.LastSlot {
		status.LastSlot = slot
	}
	status.LastAttempt = &now
	status.Error = ""
	next := s.state
	next.Status = status
	if err := s.storeLocked(next); err != nil {
		return err
	}
	s.running = true
	s.workers.Add(1)
	go s.run(task, status, recovering)
	return nil
}

func (s *Service) run(task Task, status Status, recovering bool) {
	defer s.workers.Done()
	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Hour)
	defer cancel()
	p := newPeer(task)
	defer p.CloseIdleConnections()
	id := status.Pending
	var entries []Entry
	var facts []fs.FileInfo
	var skipped, uploaded int
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt != 0 {
			timer := time.NewTimer(time.Duration(attempt) * 15 * time.Second)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
		}
		var result BeginResult
		err = p.probe(ctx)
		if err == nil {
			err = p.call(ctx, http.MethodGet, "/runs/"+id, nil, &result)
		}
		if err == nil && result.Version != "" {
			break
		}
		if err == nil && recovering {
			err = p.call(ctx, http.MethodDelete, "/runs/"+id, nil, nil)
			recovering = err != nil
		}
		if err == nil && entries == nil {
			entries, facts, skipped, err = s.scan(ctx, task.Source, true)
		}
		if err == nil {
			err = s.push(ctx, p, task, id, entries, facts, &uploaded)
		}
		if err == nil || ctx.Err() != nil || !shouldRetry(err) {
			break
		}
	}
	if err != nil && !shouldRetry(err) && s.ctx.Err() == nil {
		abortContext, stop := context.WithTimeout(s.ctx, 5*time.Second)
		_ = p.call(abortContext, http.MethodDelete, "/runs/"+id, nil, nil)
		stop()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	next := s.state
	if s.ctx.Err() != nil {
		next.Status.Error = ""
		if writeErr := s.storeLocked(next); writeErr != nil {
			s.state.Status.Error = writeErr.Error()
		}
		return
	}
	if err == nil || !shouldRetry(err) {
		next.Status.Pending = ""
	}
	next.Status.Uploaded, next.Status.Skipped = uploaded, skipped
	if err == nil {
		now := time.Now()
		next.Status.LastSuccess = &now
	} else {
		next.Status.Error = err.Error()
	}
	if writeErr := s.storeLocked(next); writeErr != nil {
		s.state.Status.Error = writeErr.Error()
	}
}

func (s *Service) scan(ctx context.Context, source string, hash bool) ([]Entry, []fs.FileInfo, int, error) {
	root, err := s.source(source)
	if err != nil {
		return nil, nil, 0, err
	}
	entries := make([]Entry, 0)
	facts := make([]fs.FileInfo, 0)
	var skipped int
	err = filepath.WalkDir(root, func(filename string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if filename == root {
			return nil
		}
		name := item.Name()
		lower := strings.ToLower(name)
		if filestore.IsHiddenMetadata(name) || strings.HasPrefix(lower, ".lan-copy-") || strings.HasPrefix(lower, ".upload-") {
			if item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, filename)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		shared := sharedPath(source, rel)
		if item.IsDir() {
			if protected, _ := s.files.Protection(shared); protected {
				return filepath.SkipDir
			}
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			skipped++
			return nil
		}
		if !utf8.ValidString(name) || filestore.ValidateComponent(name) != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, rel)
		}
		if len(entries) >= maxEntries {
			return ErrCapacity
		}
		entry := Entry{Path: rel, Directory: info.IsDir(), Modified: info.ModTime().UTC()}
		if !entry.Directory {
			entry.Size = info.Size()
			if hash {
				entry.Digest, err = s.hash(ctx, shared, info)
				if err != nil {
					return fmt.Errorf("%s: %w", rel, err)
				}
			}
		}
		entries = append(entries, entry)
		facts = append(facts, info)
		return nil
	})
	return entries, facts, skipped, err
}

func sharedPath(root, rel string) string {
	if root == "" {
		return rel
	}
	return root + "/" + rel
}

func sameFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && a.Mode() == b.Mode()
}

func (s *Service) hash(ctx context.Context, name string, expected fs.FileInfo) (string, error) {
	file, _, err := s.files.OpenRegular(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx, file}, expected.Size()+1))
	if err != nil {
		return "", err
	}
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if n != expected.Size() || !sameFile(expected, info) {
		return "", errChanged
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) push(ctx context.Context, p peer, task Task, id string, entries []Entry, facts []fs.FileInfo, uploaded *int) error {
	base := "/runs/" + id
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if len(data) > MaxManifest {
		return ErrCapacity
	}
	var result BeginResult
	if err := p.call(ctx, http.MethodPut, base, bytes.NewReader(data), &result); err != nil {
		return err
	}
	if result.Version != "" {
		return nil
	}
	for _, i := range result.Missing {
		if i < 0 || i >= len(entries) || entries[i].Directory {
			return errIncompatible
		}
		entry := entries[i]
		file, _, err := s.files.OpenRegular(sharedPath(task.Source, entry.Path))
		if err != nil {
			return fmt.Errorf("%w: %s: %v", errChanged, entry.Path, err)
		}
		info, statErr := file.Stat()
		if statErr != nil || !sameFile(facts[i], info) {
			_ = file.Close()
			return fmt.Errorf("%w: %s", errChanged, entry.Path)
		}
		err = p.call(ctx, http.MethodPut, base+"/files/"+strconv.Itoa(i), io.NewSectionReader(file, 0, entry.Size), nil)
		_ = file.Close()
		if err != nil {
			return err
		}
		(*uploaded)++
	}
	after, current, _, err := s.scan(ctx, task.Source, false)
	if err != nil {
		return fmt.Errorf("%w: %v", errChanged, err)
	}
	if !slices.EqualFunc(entries, after, func(a, b Entry) bool {
		a.Digest = ""
		return a == b
	}) || !slices.EqualFunc(facts, current, sameFile) {
		return errChanged
	}
	if err := p.call(ctx, http.MethodPost, base+"/commit", nil, &result); err != nil {
		return err
	}
	if result.Version == "" {
		return errIncompatible
	}
	return nil
}

type peer struct {
	*http.Client
	address, token string
}

func newPeer(task Task) peer {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Minute,
		IdleConnTimeout:       time.Minute,
	}
	return peer{Client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, address: task.Address, token: task.Token}
}

func (p peer) probe(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var response struct{ Protocol int }
	err := p.call(ctx, http.MethodGet, "/health", nil, &response)
	var remote *remoteError
	if errors.As(err, &remote) && remote.status == http.StatusNotFound {
		return errIncompatible
	}
	if err == nil && response.Protocol != Protocol {
		return errIncompatible
	}
	return err
}

func (p peer) call(ctx context.Context, method, endpoint string, body io.Reader, output any) error {
	req, err := http.NewRequestWithContext(ctx, method, p.address+"/api/backup/v1"+endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	if b, ok := body.(*io.SectionReader); ok {
		req.ContentLength = b.Size()
	}
	response, err := p.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var result struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result)
		if result.Error == "" {
			result.Error = http.StatusText(response.StatusCode)
		}
		return &remoteError{status: response.StatusCode, message: result.Error}
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, MaxManifest)).Decode(output)
}
