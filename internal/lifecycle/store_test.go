package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testID = "4cb6c5a1-2db1-4918-9981-f1bfba731049"

func testStore(t *testing.T) Store {
	return Store{Root: filepath.Join(t.TempDir(), "sessions"), CoordinatorID: CoordinatorID("/tmp/one.sock"), SessionKey: "one"}
}

func activeRecord() Record {
	return Record{State: Active, IssueID: testID, ShortID: "demo-1", Holder: "tester", AttemptID: "attempt", LeaseToken: "secret", LeaseGeneration: 3, ExpiresAt: "2099-01-01T00:00:00Z", IssueVersion: 5}
}

func TestStoreIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	for _, name := range []string{"DIBS_SESSION_KEY", "ORCA_AGENT_SESSION_ID", "CLAUDE_SESSION_ID", "CODEX_SESSION_ID"} {
		t.Setenv(name, "")
	}
	s, err := NewStore("/a/../b")
	if err != nil || s.Root != filepath.Join(home, ".local/state/dibs/sessions") || s.SessionKey != "default" || s.CoordinatorID != CoordinatorID("/b") || len(s.CoordinatorID) != 16 {
		t.Fatal("unexpected fallback store", err)
	}
	for _, name := range []string{"CODEX_SESSION_ID", "CLAUDE_SESSION_ID", "ORCA_AGENT_SESSION_ID", "DIBS_SESSION_KEY"} {
		t.Setenv(name, name)
		if SessionKey() != name {
			t.Fatal("incorrect precedence", name)
		}
	}
	for _, raw := range []string{".", "..", "../../escape", "x/y", strings.Repeat("a", 300), "a\nb"} {
		t.Setenv("DIBS_SESSION_KEY", raw)
		if !safeKey.MatchString(SessionKey()) || SessionKey() == raw {
			t.Fatal("unsafe session path")
		}
	}
}

func TestPrivateStore(t *testing.T) {
	s := testStore(t)
	r := activeRecord()
	if err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root, s.CoordinatorID, s.SessionKey)
	for _, p := range []string{s.Root, filepath.Dir(dir), dir, filepath.Join(dir, testID+".json")} {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() && info.Mode().Perm() != 0700 || !info.IsDir() && info.Mode().Perm() != 0600 {
			t.Fatal("wrong permissions")
		}
	}
	got, err := s.Load(testID)
	if err != nil || got.Version != 1 || got.CoordinatorID != s.CoordinatorID || got.SessionKey != s.SessionKey || got.LeaseToken != r.LeaseToken || got.UpdatedAt.IsZero() {
		t.Fatal("invalid record", err)
	}
	other := s
	other.CoordinatorID = CoordinatorID("/tmp/two.sock")
	if records, err := other.ListByIssue(testID); err != nil || len(records) != 0 {
		t.Fatal("crossed coordinator boundary", err)
	}
	lock, err := s.Lock(testID)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	other = s
	other.SessionKey = "second"
	if l, err := other.Lock(testID); err == nil {
		l.Close()
		t.Fatal("overlapping lease mutation")
	}
	if err := os.Chmod(filepath.Join(dir, testID+".json"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(testID); err == nil {
		t.Fatal("accepted readable credentials")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(testID); err == nil {
		t.Fatal("accepted public directory")
	}
}

func TestStoreRejectsUnsafePaths(t *testing.T) {
	for _, level := range []string{"root", "coordinator", "session", "file"} {
		t.Run(level, func(t *testing.T) {
			s := testStore(t)
			path := s.Root
			if level != "root" {
				path = filepath.Join(path, s.CoordinatorID)
			}
			if level == "session" || level == "file" {
				path = filepath.Join(path, s.SessionKey)
			}
			if level == "file" {
				path = filepath.Join(path, testID+".json")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			target := t.TempDir()
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			if err := s.Save(activeRecord()); err == nil {
				t.Fatal("saved via symlink")
			}
			if _, err := s.Load(testID); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatal("ignored symlink")
			}
			if err := s.Delete(testID); err == nil {
				t.Fatal("deleted via symlink")
			}
			if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
				t.Fatal("wrote outside store")
			}
		})
	}
	s := testStore(t)
	for _, bad := range []string{"", "..", "../../x", "demo-1", "/absolute"} {
		if _, err := s.Load(bad); err == nil {
			t.Fatal("invalid UUID")
		}
	}
	s.SessionKey = "../escape"
	if err := s.Save(activeRecord()); err == nil {
		t.Fatal("session traversal")
	}
}

func TestStoreAllowsSymlinkedAncestorOutsidePrivateRoot(t *testing.T) {
	realBase := t.TempDir()
	alias := filepath.Join(t.TempDir(), "var")
	if err := os.Symlink(realBase, alias); err != nil {
		t.Fatal(err)
	}
	s := Store{
		Root:          filepath.Join(alias, ".local", "state", "dibs", "sessions"),
		CoordinatorID: CoordinatorID("/tmp/one.sock"),
		SessionKey:    "one",
	}
	if _, err := s.Load(testID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing store error = %v, want os.ErrNotExist", err)
	}
	if err := s.Delete(testID); err != nil {
		t.Fatalf("delete missing store: %v", err)
	}
	if err := s.Save(activeRecord()); err != nil {
		t.Fatalf("save via symlinked ancestor: %v", err)
	}
	got, err := s.Load(testID)
	if err != nil || got.LeaseToken != "secret" {
		t.Fatalf("load via symlinked ancestor: %+v (%v)", got, err)
	}
	if err := s.Delete(testID); err != nil {
		t.Fatalf("delete via symlinked ancestor: %v", err)
	}
}
