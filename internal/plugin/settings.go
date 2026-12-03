package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const SettingsFileName = "plugin-settings.json"
const settingsBackupName = ".plugin-settings-backup.json"

var networkPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)

// Settings is the host-side plugin network configuration. AppliedFingerprint
// records the settings last used to create containers.
type Settings struct {
	NetworkMode        string `json:"networkMode"`
	Network            string `json:"network"`
	APIBaseURL         string `json:"apiBaseURL"`
	AppliedFingerprint string `json:"appliedFingerprint,omitempty"`
}

func DefaultSettings() Settings {
	return Settings{NetworkMode: "loopback", Network: "plugin-network"}
}

func normalizeSettings(s Settings) Settings {
	if s.NetworkMode == "" {
		s.NetworkMode = "loopback"
	}
	if s.Network == "" {
		s.Network = "plugin-network"
	}
	s.APIBaseURL = strings.TrimSpace(s.APIBaseURL)
	return s
}

func ValidateSettings(s Settings) error {
	s = normalizeSettings(s)
	if s.NetworkMode != "loopback" && s.NetworkMode != "container" {
		return errors.New("插件网络模式必须为 loopback 或 container")
	}
	if !networkPattern.MatchString(s.Network) {
		return errors.New("网络名称需以字母或数字开头，只包含字母、数字、点、下划线或连字符，最长 63 字符")
	}
	if s.APIBaseURL != "" {
		if len(s.APIBaseURL) > 512 {
			return errors.New("插件 API 地址不能超过 512 字符")
		}
		parsed, err := url.Parse(s.APIBaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
			return errors.New("插件 API 地址必须是 http 或 https 绝对地址，且不能包含用户信息")
		}
	}
	return nil
}

func (s Settings) Fingerprint() string {
	s = normalizeSettings(s)
	s.AppliedFingerprint = ""
	data, _ := json.Marshal(s)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s Settings) WithAppliedFingerprint(value string) Settings {
	s = normalizeSettings(s)
	s.AppliedFingerprint = value
	return s
}

func LoadSettings(dataDir string) (Settings, bool, error) {
	name := filepath.Join(dataDir, SettingsFileName)
	backup := filepath.Join(dataDir, settingsBackupName)
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		if _, backupErr := os.Lstat(backup); backupErr == nil {
			if err := os.Rename(backup, name); err != nil {
				return Settings{}, false, err
			}
			if err := syncSettingsDirectory(dataDir); err != nil {
				return Settings{}, false, err
			}
			data, err = os.ReadFile(name)
		} else if !errors.Is(backupErr, os.ErrNotExist) {
			return Settings{}, false, backupErr
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, false, nil
	}
	if err != nil {
		return Settings{}, false, err
	}
	var settings Settings
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		return Settings{}, false, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Settings{}, false, errors.New("plugin settings contain trailing data")
	}
	settings = normalizeSettings(settings)
	if err := ValidateSettings(settings); err != nil {
		return Settings{}, false, err
	}
	return settings, true, nil
}

func SaveSettings(dataDir string, settings Settings) error {
	settings = normalizeSettings(settings)
	if err := ValidateSettings(settings); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dataDir, ".plugin-settings-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0o600); err == nil {
		_, err = file.Write(append(data, '\n'))
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	destination := filepath.Join(dataDir, SettingsFileName)
	backup := filepath.Join(dataDir, settingsBackupName)
	oldExists := false
	if _, statErr := os.Lstat(destination); statErr == nil {
		if err = os.Rename(destination, backup); err != nil {
			return err
		}
		oldExists = true
		if err = syncSettingsDirectory(dataDir); err != nil {
			return errors.Join(err, os.Rename(backup, destination), syncSettingsDirectory(dataDir))
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if err = os.Rename(name, destination); err != nil {
		if oldExists {
			return errors.Join(err, os.Rename(backup, destination), syncSettingsDirectory(dataDir))
		}
		return err
	}
	if err = syncSettingsDirectory(dataDir); err != nil {
		rollbackErr := os.Remove(destination)
		if oldExists {
			rollbackErr = errors.Join(rollbackErr, os.Rename(backup, destination))
		}
		return errors.Join(err, rollbackErr, syncSettingsDirectory(dataDir))
	}
	if oldExists {
		if err = os.Remove(backup); err != nil {
			return err
		}
		return syncSettingsDirectory(dataDir)
	}
	return nil
}

func syncSettingsDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
