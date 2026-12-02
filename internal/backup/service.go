package backup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lan-copy/internal/filestore"
)

const Protocol = 1
const MaxManifest = 32 << 20

var (
	ErrInvalid         = errors.New("备份配置或请求无效")
	ErrAuth            = errors.New("备份接收已停用，或令牌无效")
	ErrEnableReceiver  = errors.New("请先启用接收备份")
	ErrReceiverActive  = errors.New("请先关闭接收，再删除全部备份")
	ErrVersionsChanged = errors.New("备份版本已变化，请刷新列表后重新确认")
	ErrSendingDisabled = errors.New("发送备份已关闭")
	ErrBusy            = errors.New("备份任务正在运行")
	ErrMissing         = errors.New("备份会话不存在或已过期")
	ErrIncomplete      = errors.New("备份文件缺失或校验失败")
	ErrCapacity        = errors.New("备份超过暂存限制")
)

type Receiver struct {
	Path    string `json:"path"`
	Keep    int    `json:"keep"`
	Enabled bool   `json:"enabled"`
	Token   string `json:"token,omitempty"`
}

type Task struct {
	Source  string `json:"source"`
	Address string `json:"address"`
	Token   string `json:"token,omitempty"`
	Time    string `json:"time"`
	Zone    string `json:"zone"`
	Enabled bool   `json:"enabled"`
}

type Status struct {
	LastAttempt *time.Time `json:"lastAttempt,omitempty"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	LastSlot    string     `json:"lastSlot,omitempty"`
	Pending     string     `json:"pending,omitempty"`
	Error       string     `json:"error,omitempty"`
	Skipped     int        `json:"skipped"`
	Uploaded    int        `json:"uploaded"`
}

type settings struct {
	Receiver         Receiver `json:"receiver"`
	ReceiverReleased bool     `json:"receiverReleased,omitempty"`
	Task             Task     `json:"task"`
	Status           Status   `json:"status"`
}

type View struct {
	Receiver       Receiver   `json:"receiver"`
	Task           Task       `json:"task"`
	Status         Status     `json:"status"`
	Running        bool       `json:"running"`
	Next           *time.Time `json:"next,omitempty"`
	RetentionError string     `json:"retentionError,omitempty"`
}

type Service struct {
	files          *filestore.Store
	resources      *filestore.Resources
	filename       string
	mu             sync.Mutex
	state          settings
	running        bool
	ctx            context.Context
	cancel         context.CancelFunc
	workers        sync.WaitGroup
	receiveMu      sync.Mutex
	session        *receiveSession
	retentionError string
}

func New(files *filestore.Store, resources *filestore.Resources, dir string) (*Service, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{files: files, resources: resources, filename: filepath.Join(dir, "backup.json"), ctx: ctx, cancel: cancel}
	data, err := os.ReadFile(s.filename)
	if err == nil {
		err = json.Unmarshal(data, &s.state)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		cancel()
		return nil, err
	}
	if root := s.state.Receiver.Path; root != "" && !s.state.ReceiverReleased {
		// Keep protection registered even if the target was removed while offline.
		if err := files.GuardBackup(root, false, nil); err != nil {
			cancel()
			return nil, err
		}
		s.prune(s.state.Receiver)
	}
	return s, nil
}

func (s *Service) storeLocked(next settings) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(s.filename), ".backup-settings-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), s.filename); err != nil {
		return err
	}
	s.state = next
	return nil
}

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := View{Receiver: s.state.Receiver, Task: s.state.Task, Status: s.state.Status, Running: s.running, RetentionError: s.retentionError}
	view.Task.Token = ""
	if view.Task.Enabled {
		_, next := schedule(view.Task, time.Now())
		view.Next = &next
	}
	return view
}

func (s *Service) ConfigureReceiver(input Receiver, rotate bool) error {
	if input.Path == "" || input.Keep < 1 || input.Keep > 90 {
		return ErrInvalid
	}
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	s.mu.Lock()
	next := s.state
	if next.Receiver.Path != "" && next.Receiver.Path != input.Path {
		s.mu.Unlock()
		return ErrInvalid
	}
	previous := next.Receiver
	if !input.Enabled && (previous.Path == "" || rotate) {
		s.mu.Unlock()
		return ErrEnableReceiver
	}
	input.Token = previous.Token
	if input.Enabled && (input.Token == "" || rotate) {
		input.Token = randomID() + randomID()
	}
	next.Receiver = input
	var err error
	if input.Enabled {
		next.ReceiverReleased = false
		err = s.files.GuardBackup(input.Path, true, func() error { return s.storeLocked(next) })
		if errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("接收目录已被普通文件或非空文件夹占用: %w", err)
		}
	} else {
		err = s.storeLocked(next)
	}
	s.mu.Unlock()
	if err == nil && !next.ReceiverReleased {
		if !input.Enabled || input.Token != previous.Token {
			s.dropSession()
		}
		s.prune(input)
	}
	return err
}

// The receive lock serializes this change with configuration and version deletion.
func (s *Service) releaseEmptyReceiver(r Receiver) error {
	if r.Enabled {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.state
	next.ReceiverReleased = true
	return s.files.ReleaseEmptyBackup(r.Path, func() error {
		if err := s.storeLocked(next); err != nil {
			return err
		}
		s.retentionError = ""
		return nil
	})
}

func (s *Service) receiver(token string) (Receiver, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.state.Receiver
	if !r.Enabled || r.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(r.Token)) != 1 {
		return Receiver{}, ErrAuth
	}
	return r, nil
}

func (s *Service) Start() {
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			s.tick()
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) Close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.workers.Wait()
	s.receiveMu.Lock()
	defer s.receiveMu.Unlock()
	s.dropSession()
}

func (s *Service) tick() {
	if s.ctx.Err() != nil {
		return
	}
	s.receiveMu.Lock()
	if s.session != nil && time.Since(s.session.touched) > time.Hour {
		s.dropSession()
	}
	if s.session == nil {
		s.mu.Lock()
		r := s.state.Receiver
		retry := !s.state.ReceiverReleased && s.retentionError != ""
		s.mu.Unlock()
		if retry {
			s.prune(r)
		}
	}
	s.receiveMu.Unlock()
	_ = s.launch(false)
}
