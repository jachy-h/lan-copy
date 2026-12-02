package backup

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"lan-copy/internal/filestore"
)

type ReceivedVersion struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Created time.Time `json:"created"`
}

type ReceivedVersions struct {
	Receiving bool              `json:"receiving"`
	Busy      bool              `json:"busy"`
	Versions  []ReceivedVersion `json:"versions"`
}

func (s *Service) receiverSettings() Receiver {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.ReceiverReleased {
		return Receiver{}
	}
	return s.state.Receiver
}

func (s *Service) ReceivedVersions() (ReceivedVersions, error) {
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	r := s.receiverSettings()
	list := ReceivedVersions{Receiving: r.Enabled, Busy: s.session != nil, Versions: []ReceivedVersion{}}
	if r.Path == "" {
		return list, nil
	}
	versions, _, err := s.versions(r.Path)
	if !r.Enabled && errors.Is(err, fs.ErrNotExist) {
		return list, nil
	}
	if err != nil {
		return list, err
	}
	for _, name := range slices.Backward(versions) {
		created, _ := time.Parse(timestamp, name[:len(timestamp)])
		list.Versions = append(list.Versions, ReceivedVersion{Name: name, Path: path.Join(r.Path, name), Created: created})
	}
	return list, nil
}

// DeleteReceived accepts either one published version name or the exact set
// shown when the user confirmed a bulk deletion.
func (s *Service) DeleteReceived(name string, all []string) error {
	if (name == "") == (len(all) == 0) {
		return ErrInvalid
	}
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	r := s.receiverSettings()
	if name == "" && r.Enabled {
		return ErrReceiverActive
	}
	if s.session != nil {
		return ErrBusy
	}
	if r.Path == "" {
		return ErrMissing
	}
	versions, root, err := s.versions(r.Path)
	if err != nil {
		return err
	}
	if name != "" {
		if !slices.Contains(versions, name) {
			return ErrMissing
		}
		versions = []string{name}
	} else {
		slices.Sort(all)
		if !slices.Equal(versions, all) {
			return ErrVersionsChanged
		}
	}
	for _, version := range versions {
		if err = removeVersion(root, version); err != nil {
			break
		}
	}
	if err == nil {
		err = s.releaseEmptyReceiver(r)
	}
	if err != nil {
		s.mu.Lock()
		s.retentionError = err.Error()
		s.mu.Unlock()
	}
	return err
}

func removeVersion(root, version string) error {
	staging := filepath.Join(root, prunePrefix+version[len(timestamp)+1:])
	if err := os.Rename(filepath.Join(root, version), staging); err != nil {
		return err
	}
	if err := filestore.SyncBackupDirectory(root); err != nil {
		return err
	}
	return os.RemoveAll(staging)
}
