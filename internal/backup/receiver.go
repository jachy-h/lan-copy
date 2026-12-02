package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lan-copy/internal/filestore"
)

const stagePrefix = ".lan-copy-backup-stage-"
const prunePrefix = ".lan-copy-backup-prune-"
const receiptName = ".lan-copy-backup-manifest"
const timestamp = "2006-01-02_15-04-05.000000000Z"
const maxEntries = 100000

type Entry struct {
	Path      string    `json:"path"`
	Directory bool      `json:"directory,omitempty"`
	Size      int64     `json:"size,omitempty"`
	Modified  time.Time `json:"modified"`
	Digest    string    `json:"sha256,omitempty"`
}

type BeginResult struct {
	Missing []int  `json:"missing"`
	Version string `json:"version,omitempty"`
}

type receiveSession struct {
	id, stage string
	manifest  []Entry
	missing   map[int]bool
	touched   time.Time
	bytes     int64
}

func validID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && err == nil && strings.ToLower(id) == id
}

func validateManifest(entries []Entry, limit int64) (int64, error) {
	if len(entries) > maxEntries {
		return 0, ErrCapacity
	}
	paths := make(map[string]Entry, len(entries))
	var total int64
	for _, entry := range entries {
		parts := strings.Split(entry.Path, "/")
		for _, part := range parts {
			if !utf8.ValidString(part) || filestore.ValidateComponent(part) != nil || filestore.IsHiddenMetadata(part) {
				return 0, fmt.Errorf("%w: %q", ErrInvalid, entry.Path)
			}
		}
		key := strings.ToLower(entry.Path)
		if _, found := paths[key]; found {
			return 0, fmt.Errorf("%w: 重复或大小写冲突 %q", ErrInvalid, entry.Path)
		}
		if entry.Directory {
			if entry.Size != 0 || entry.Digest != "" {
				return 0, ErrInvalid
			}
		} else {
			decoded, err := hex.DecodeString(entry.Digest)
			if err != nil || len(decoded) != sha256.Size || entry.Size < 0 {
				return 0, ErrInvalid
			}
			if entry.Size > limit-total {
				return 0, ErrCapacity
			}
			total += entry.Size
		}
		paths[key] = entry
	}
	for _, entry := range entries {
		if last := strings.LastIndexByte(entry.Path, '/'); last >= 0 {
			parent := entry.Path[:last]
			dir := paths[strings.ToLower(parent)]
			if !dir.Directory || dir.Path != parent {
				return 0, fmt.Errorf("%w: 缺少父目录 %q", ErrInvalid, parent)
			}
		}
	}
	return total, nil
}

func (s *Service) Probe(token string) error {
	r, err := s.receiver(token)
	if err != nil {
		return err
	}
	if _, err = s.files.Path(r.Path); err != nil {
		return fmt.Errorf("%w: 接收目录不可用", ErrInvalid)
	}
	return nil
}

func (s *Service) Begin(ctx context.Context, token, id string, entries []Entry) (BeginResult, error) {
	if !validID(id) {
		return BeginResult{}, ErrInvalid
	}
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	r, err := s.receiver(token)
	if err != nil {
		return BeginResult{}, err
	}
	versions, root, err := s.versions(r.Path)
	if err != nil {
		return BeginResult{}, err
	}
	if version := findVersion(versions, id); version != "" {
		return BeginResult{Version: version}, nil
	}
	if p := s.session; p != nil {
		if p.id != id || !slices.Equal(p.manifest, entries) {
			return BeginResult{}, ErrBusy
		}
		p.touched = time.Now()
		return p.result(), nil
	}
	limit := s.resources.Snapshot().StagingGiB << 30
	total, err := validateManifest(entries, limit)
	if err != nil {
		return BeginResult{}, err
	}
	if !s.resources.Begin() {
		return BeginResult{}, ErrCapacity
	}
	if !s.resources.Reserve(total) {
		s.resources.End()
		return BeginResult{}, ErrCapacity
	}
	stage := filepath.Join(root, stagePrefix+id)
	if err := os.Mkdir(stage, 0700); err != nil {
		s.resources.Release(total)
		s.resources.End()
		return BeginResult{}, err
	}
	p := &receiveSession{id: id, stage: stage, manifest: entries, missing: make(map[int]bool), bytes: total}
	s.session = p
	ready := false
	defer func() {
		if !ready {
			s.dropSession()
		}
	}()
	var previous string
	matching := make(map[string]Entry)
	if len(versions) != 0 {
		previous = versions[len(versions)-1]
		if previousEntries, err := loadReceipt(root, previous); err == nil {
			for _, entry := range previousEntries {
				matching[entry.Path] = entry
			}
		}
	}
	dirs := make([]string, 0)
	for _, entry := range entries {
		if entry.Directory {
			dirs = append(dirs, entry.Path)
		}
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return BeginResult{}, err
		}
		if err := os.Mkdir(filepath.Join(stage, filepath.FromSlash(dir)), 0755); err != nil {
			return BeginResult{}, fmt.Errorf("创建备份目录 %q: %w", dir, err)
		}
	}
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return BeginResult{}, err
		}
		target := filepath.Join(stage, filepath.FromSlash(entry.Path))
		if entry.Directory {
			continue
		}
		old, exists := matching[entry.Path]
		if exists && !old.Directory && old.Size == entry.Size && old.Digest == entry.Digest {
			file, _, openErr := s.files.OpenRegular(strings.Join([]string{r.Path, previous, entry.Path}, "/"))
			if openErr == nil {
				copyErr := writeEntry(ctx, target, entry, file)
				_ = file.Close()
				if copyErr == nil {
					continue
				}
				if !errors.Is(copyErr, ErrIncomplete) {
					return BeginResult{}, copyErr
				}
			}
		}
		p.missing[i] = true
	}
	p.touched = time.Now()
	ready = true
	return p.result(), nil
}

func (p *receiveSession) result() BeginResult {
	missing := make([]int, 0, len(p.missing))
	for i := range p.missing {
		missing = append(missing, i)
	}
	slices.Sort(missing)
	return BeginResult{Missing: missing}
}

func (s *Service) Upload(ctx context.Context, token, id string, index int, body io.Reader) error {
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	if _, err := s.receiver(token); err != nil {
		return err
	}
	p := s.session
	if p == nil || p.id != id {
		return ErrMissing
	}
	if index < 0 || index >= len(p.manifest) || p.manifest[index].Directory {
		return ErrInvalid
	}
	defer func() { p.touched = time.Now() }()
	if !p.missing[index] {
		return nil
	}
	entry := p.manifest[index]
	if err := writeEntry(ctx, filepath.Join(p.stage, filepath.FromSlash(entry.Path)), entry, body); err != nil {
		return err
	}
	delete(p.missing, index)
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func writeEntry(ctx context.Context, target string, entry Entry, source io.Reader) error {
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		_ = file.Close()
		if !done {
			_ = os.Remove(target)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, h), io.LimitReader(contextReader{ctx, source}, entry.Size+1))
	if err != nil {
		return err
	}
	if n != entry.Size || hex.EncodeToString(h.Sum(nil)) != entry.Digest {
		return fmt.Errorf("%w: %s", ErrIncomplete, entry.Path)
	}
	if err := os.Chtimes(target, entry.Modified, entry.Modified); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	done = true
	return nil
}

func (s *Service) Version(token, id string) (string, error) {
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	r, err := s.receiver(token)
	if err != nil {
		return "", err
	}
	versions, _, err := s.versions(r.Path)
	return findVersion(versions, id), err
}

func (s *Service) Abort(token, id string) error {
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	if _, err := s.receiver(token); err != nil {
		return err
	}
	if s.session != nil && s.session.id == id {
		s.dropSession()
	}
	return nil
}

func (s *Service) Commit(token, id string) (string, error) {
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	r, err := s.receiver(token)
	if err != nil {
		return "", err
	}
	versions, root, err := s.versions(r.Path)
	if err != nil {
		return "", err
	}
	if version := findVersion(versions, id); version != "" {
		return version, nil
	}
	p := s.session
	if p == nil || p.id != id {
		return "", ErrMissing
	}
	if len(p.missing) != 0 {
		return "", ErrIncomplete
	}
	content, err := json.Marshal(p.manifest)
	if err != nil {
		return "", err
	}
	receipt := filepath.Join(p.stage, receiptName)
	if err := filestore.WriteDurableFile(receipt, content, 0600); err != nil {
		_ = os.Remove(receipt)
		return "", err
	}
	for _, entry := range p.manifest {
		if entry.Directory {
			dir := filepath.Join(p.stage, filepath.FromSlash(entry.Path))
			if err := errors.Join(os.Chtimes(dir, entry.Modified, entry.Modified), filestore.SyncBackupDirectory(dir)); err != nil {
				_ = os.Remove(receipt)
				return "", err
			}
		}
	}
	version := time.Now().UTC().Format(timestamp) + "-" + id
	if err := s.files.PublishBackup(r.Path, p.stage, version); err != nil {
		if _, statErr := os.Stat(filepath.Join(root, version, receiptName)); statErr != nil {
			_ = os.Remove(receipt)
			return "", err
		}
	}
	s.dropSession()
	s.prune(r)
	return version, nil
}

func (s *Service) dropSession() {
	if p := s.session; p != nil {
		_ = os.RemoveAll(p.stage)
		s.resources.Release(p.bytes)
		s.resources.End()
		s.session = nil
	}
}

func (s *Service) cleanStages(name string) error {
	root, err := s.files.Path(name)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, staging := strings.CutPrefix(entry.Name(), stagePrefix)
		if !staging {
			id, staging = strings.CutPrefix(entry.Name(), prunePrefix)
		}
		if staging && validID(id) && (s.session == nil || id != s.session.id) {
			if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) versions(name string) ([]string, string, error) {
	root, err := s.files.Path(name)
	if err != nil {
		return nil, "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, "", err
	}
	var versions []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() || len(n) != len(timestamp)+33 || n[len(timestamp)] != '-' || !validID(n[len(timestamp)+1:]) {
			continue
		}
		if _, err := time.Parse(timestamp, n[:len(timestamp)]); err != nil {
			continue
		}
		if info, err := os.Lstat(filepath.Join(root, n, receiptName)); err == nil && info.Mode().IsRegular() {
			versions = append(versions, n)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
	}
	return versions, root, nil
}

func findVersion(versions []string, id string) string {
	if validID(id) {
		for _, version := range versions {
			if strings.HasSuffix(version, "-"+id) {
				return version
			}
		}
	}
	return ""
}

func loadReceipt(root, version string) ([]Entry, error) {
	file, err := os.Open(filepath.Join(root, version, receiptName))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var entries []Entry
	err = json.NewDecoder(io.LimitReader(file, MaxManifest)).Decode(&entries)
	return entries, err
}

func (s *Service) prune(r Receiver) {
	if r.Path == "" || r.Keep < 1 {
		return
	}
	versions, root, err := s.versions(r.Path)
	if err == nil {
		err = s.cleanStages(r.Path)
	}
	for err == nil && len(versions) > r.Keep {
		err = removeVersion(root, versions[0])
		versions = versions[1:]
	}
	if !r.Enabled && errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err == nil {
		err = s.releaseEmptyReceiver(r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retentionError = ""
	if err != nil {
		s.retentionError = err.Error()
	}
}
