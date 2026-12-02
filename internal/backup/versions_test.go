package backup

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"lan-copy/internal/filestore"
)

func TestBackupReleasedDirectoryRemainsDeletable(t *testing.T) {
	shared, data := t.TempDir(), t.TempDir()
	const name, token = "备份", "old-token"
	target := filepath.Join(shared, name)
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	previous := Receiver{Path: name, Keep: 7, Token: token}
	legacy, err := json.Marshal(settings{Receiver: previous})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "backup.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}

	open := func() (*Service, *filestore.Store) {
		t.Helper()
		files := filestore.New(shared, data)
		service, err := New(files, filestore.NewResources(filestore.DefaultResourceConfig), data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(service.Close)
		return service, files
	}
	service, files := open()
	if protected, _ := files.Protection(name); protected {
		t.Fatal("legacy empty backup directory remained protected")
	}
	if _, err := files.MutateDirectory("delete", filestore.Mutation{Path: name}, nil); err != nil {
		t.Fatal(err)
	}
	service.Close()
	service, files = open()
	if err := service.ConfigureReceiver(previous, false); err != nil {
		t.Fatal(err)
	}
	if list, err := service.ReceivedVersions(); err != nil || list.Receiving || len(list.Versions) != 0 {
		t.Fatalf("missing disabled directory: %+v %v", list, err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("disabled settings recreated the directory: %v", err)
	}

	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(target, "local.txt")
	if err := os.WriteFile(file, []byte("ordinary file"), 0644); err != nil {
		t.Fatal(err)
	}
	service.Close()
	service, files = open()
	previous.Enabled = true
	if err := service.ConfigureReceiver(previous, false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("enable should reject an occupied directory: %v", err)
	}
	if protected, _ := files.Protection(name); protected {
		t.Fatal("restart re-protected the released directory")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "ordinary file" {
		t.Fatalf("ordinary file changed: %q %v", data, err)
	}
	if _, err := files.MutateDirectory("delete", filestore.Mutation{Path: name, Recursive: true}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := service.ConfigureReceiver(previous, false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("enable should reject an ordinary file at the receiving path: %v", err)
	}
	if err := files.DeleteFile(name); err != nil {
		t.Fatal(err)
	}
	if err := service.ConfigureReceiver(previous, false); err != nil {
		t.Fatal(err)
	}
	if err := service.Probe(token); err != nil {
		t.Fatal(err)
	}
	if _, err := files.MutateDirectory("delete", filestore.Mutation{Path: name}, nil); !errors.Is(err, filestore.ErrProtected) {
		t.Fatalf("enabled empty directory should be protected: %v", err)
	}
	previous.Enabled = false
	if err := service.ConfigureReceiver(previous, false); err != nil {
		t.Fatal(err)
	}
	if _, err := files.MutateDirectory("delete", filestore.Mutation{Path: name}, nil); err != nil {
		t.Fatal(err)
	}
}
