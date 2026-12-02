package filestore

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var ErrProtected = errors.New("备份目录受保护")

// GuardBackup registers the sole receiving directory, under the mutation lock.
func (s *Store) GuardBackup(name string, create bool, persist func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" || (s.backupName() != "" && s.backupName() != name) {
		return fs.ErrInvalid
	}
	for _, component := range strings.Split(name, "/") {
		if ValidateComponent(component) != nil || IsHiddenMetadata(component) {
			return fs.ErrInvalid
		}
	}
	if !create {
		s.backup.Store(&name)
		return nil
	}
	parent, base := path.Split(name)
	parent = strings.TrimSuffix(parent, "/")
	dir, err := s.Path(parent)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, base)
	existing, err := s.Path(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err = os.Mkdir(target, 0755); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		info, err := os.Stat(existing)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fs.ErrExist
		}
		if s.backupName() == "" {
			entries, err := os.ReadDir(existing)
			if err != nil {
				return err
			}
			if len(entries) != 0 {
				return fs.ErrExist
			}
		}
	}
	if persist != nil {
		if err := persist(); err != nil {
			return err
		}
	}
	s.backup.Store(&name)
	return nil
}

// ReleaseEmptyBackup removes the write guard only when the managed directory
// is empty or absent. Persisting the release first preserves it across restarts.
func (s *Store) ReleaseEmptyBackup(name string, persist func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" || name != s.backupName() {
		return nil
	}
	target, err := s.Path(name)
	if err == nil {
		var entries []os.DirEntry
		entries, err = os.ReadDir(target)
		if err == nil && len(entries) != 0 {
			return nil
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := persist(); err != nil {
		return err
	}
	s.backup.Store(nil)
	return nil
}

func (s *Store) backupName() string {
	if name := s.backup.Load(); name != nil {
		return *name
	}
	return ""
}

func (s *Store) Protection(name string) (protected, contains bool) {
	root := s.backupName()
	name = path.Clean(name)
	if name == "." {
		name = ""
	}
	if name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
		return false, false
	}
	if root == "" {
		return false, false
	}
	// Compare directory identities as well as paths for case, normalization
	// and Windows short-name aliases.
	if root == name || strings.HasPrefix(name, root+"/") {
		return true, false
	}
	if name == "" || strings.HasPrefix(root, name+"/") {
		return false, true
	}
	rootInfo, err := os.Stat(filepath.Join(s.dir, filepath.FromSlash(root)))
	if err == nil {
		for current := name; current != "." && current != ""; current = path.Dir(current) {
			info, err := os.Stat(filepath.Join(s.dir, filepath.FromSlash(current)))
			if err == nil && os.SameFile(rootInfo, info) {
				return true, false
			}
		}
	}
	info, err := os.Stat(filepath.Join(s.dir, filepath.FromSlash(name)))
	if err == nil && info.IsDir() {
		for current := path.Dir(root); current != "."; current = path.Dir(current) {
			ancestor, err := os.Stat(filepath.Join(s.dir, filepath.FromSlash(current)))
			if err == nil && os.SameFile(info, ancestor) {
				return false, true
			}
		}
	}
	return false, false
}

func (s *Store) checkWriteLocked(name string, subtree bool) error {
	protected, contains := s.Protection(name)
	if protected || (subtree && contains) {
		return ErrProtected
	}
	return nil
}

// PublishBackup makes a complete staged directory visible in one rename.
func (s *Store) PublishBackup(root, stage, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if root != s.backupName() || root == "" || ValidateComponent(version) != nil {
		return fs.ErrInvalid
	}
	target, err := s.Path(root)
	if err != nil {
		return err
	}
	if filepath.Dir(stage) != target || !strings.HasPrefix(filepath.Base(stage), ".lan-copy-backup-stage-") {
		return fs.ErrInvalid
	}
	final := filepath.Join(target, version)
	if _, err := os.Lstat(final); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		return fs.ErrExist
	}
	if err := os.Rename(stage, final); err != nil {
		return err
	}
	return syncDirectory(target)
}

// SyncBackupDirectory persists directory entries before publication.
func SyncBackupDirectory(name string) error { return syncDirectory(name) }
