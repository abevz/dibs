// Package lifecycle persists private lease credentials and replayable mutations.
package lifecycle

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

type Store struct {
	Root          string
	CoordinatorID string
	SessionKey    string
}

func CoordinatorID(socketPath string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(socketPath)))
	return fmt.Sprintf("%x", sum[:8])
}

var safeKey = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,127}$`)
var safeCoordinator = regexp.MustCompile(`^[0-9a-f]{16}$`)

func explicitKey(names ...string) string {
	for _, name := range names {
		if key := os.Getenv(name); key != "" {
			// Hash unsafe keys instead of collapsing distinct names to one path.
			if safeKey.MatchString(key) && !hashedKey.MatchString(key) {
				return key
			}
			return fmt.Sprintf("session-%x", sha256.Sum256([]byte(key)))
		}
	}
	return ""
}

// Keep the encoded namespace disjoint from literal conversation names.
var hashedKey = regexp.MustCompile(`^session-[0-9a-f]{64}$`)

func SessionKey() string {
	if k := explicitKey("DIBS_SESSION_KEY", "ORCA_AGENT_SESSION_ID", "CLAUDE_SESSION_ID", "CODEX_SESSION_ID"); k != "" {
		return k
	}
	return "default"
}

// NewMCPStore never falls back to the shared default directory.
func NewMCPStore(socketPath string) (*Store, error) {
	key := explicitKey("DIBS_MCP_SESSION_KEY", "DIBS_SESSION_KEY", "ORCA_AGENT_SESSION_ID", "CLAUDE_SESSION_ID", "CODEX_SESSION_ID")
	if key == "" {
		return nil, nil
	}
	s, err := NewStore(socketPath)
	if err != nil {
		return nil, err
	}
	s.SessionKey = key
	return &s, nil
}

func NewStore(socketPath string) (Store, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Store{}, err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return Store{filepath.Join(base, "dibs", "sessions"), CoordinatorID(socketPath), SessionKey()}, nil
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// Pin the parent directory so OS-level ancestor symlinks (such as /var ->
// /private/var on macOS) work, then walk the private session store subtree
// strictly with O_NOFOLLOW and mode 0700 checks.
func (s Store) directory(session string, create bool) (*os.File, error) {
	if !filepath.IsAbs(s.Root) || filepath.Clean(s.Root) != s.Root || s.Root == "/" || !safeCoordinator.MatchString(s.CoordinatorID) || (session != "" && !safeKey.MatchString(session)) {
		return nil, errors.New("invalid session store path")
	}
	parent := filepath.Dir(s.Root)
	if create {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, fmt.Errorf("create session parent directory: %w", err)
		}
	}
	parentFD, err := unix.Open(parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open session parent directory: %w", err)
	}
	dir := os.NewFile(uintptr(parentFD), parent)
	parts := []string{filepath.Base(s.Root), s.CoordinatorID}
	if session != "" {
		parts = append(parts, session)
	}
	for _, part := range parts {
		fd := int(dir.Fd())
		if create {
			if err := unix.Mkdirat(fd, part, 0700); err == nil {
				if err := dir.Sync(); err != nil {
					dir.Close()
					return nil, err
				}
			} else if !errors.Is(err, unix.EEXIST) {
				dir.Close()
				return nil, err
			}
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		dir.Close()
		if err != nil {
			return nil, fmt.Errorf("open session directory %q: %w", part, err)
		}
		dir = os.NewFile(uintptr(next), part)
		if err := checkPrivate(dir, unix.S_IFDIR, 0700); err != nil {
			dir.Close()
			return nil, err
		}
	}
	return dir, nil
}

func checkPrivate(f *os.File, kind, mode uint32) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if uint32(st.Mode)&unix.S_IFMT != kind || uint32(st.Mode)&0777 != mode || int(st.Uid) != os.Geteuid() || (kind == unix.S_IFREG && st.Nlink != 1) {
		return errors.New("unsafe session store ownership, type or permissions")
	}
	return nil
}

func openFile(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	if err := checkPrivate(f, unix.S_IFREG, 0600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Lock serializes the whole read/request/write sequence across sessions.
// Closing the returned file (including on process exit) releases the lock.
func (s Store) Lock(id string) (*os.File, error) {
	if !validID(id) {
		return nil, errors.New("invalid issue UUID")
	}
	dir, err := s.directory("", true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := openFile(dir, "."+id+".lock", unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("session lease busy, retry: %w", err)
	}
	return f, nil
}

func (s Store) sessionDir(id string, create bool) (*os.File, error) {
	if !validID(id) || s.SessionKey == "" {
		return nil, errors.New("invalid issue UUID or session key")
	}
	return s.directory(s.SessionKey, create)
}

func (s Store) Load(id string) (Record, error) {
	dir, err := s.sessionDir(id, false)
	if err != nil {
		return Record{}, err
	}
	defer dir.Close()
	return s.loadRecord(dir, id)
}

func (s Store) loadRecord(dir *os.File, id string) (Record, error) {
	f, err := openFile(dir, id+".json", unix.O_RDONLY)
	if err != nil {
		return Record{}, err
	}
	defer f.Close()
	var r Record
	dec := json.NewDecoder(f)
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || r.Version != 1 || r.CoordinatorID != s.CoordinatorID || r.IssueID != id || !r.valid() {
		return Record{}, errors.New("invalid session lease record")
	}
	// The rename is the adoption commit point, even if the process stopped
	// before clearing the transfer marker.
	if r.SessionKey != s.SessionKey {
		if r.Transfer == nil || r.Transfer.To != s.SessionKey || r.Transfer.At == "" {
			return Record{}, errors.New("wrong lease session")
		}
		r.SessionKey, r.Transfer, r.LeaseHandle = s.SessionKey, nil, ""
	}
	return r, nil
}

func checkDestination(dir *os.File, name string) error {
	f, err := openFile(dir, name, unix.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func (s Store) Save(r Record) error {
	if !r.valid() || (r.SessionKey != "" && r.SessionKey != s.SessionKey) || (r.CoordinatorID != "" && r.CoordinatorID != s.CoordinatorID) || (r.Version != 0 && r.Version != 1) {
		return errors.New("invalid session lease record")
	}
	dir, err := s.sessionDir(r.IssueID, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	name := r.IssueID + ".json"
	if err := checkDestination(dir, name); err != nil {
		return err
	}
	tmp := "." + uuid.NewString() + ".tmp"
	f, err := openFile(dir, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY)
	if err != nil {
		return err
	}
	fd := int(dir.Fd())
	defer unix.Unlinkat(fd, tmp, 0)
	r.Version, r.CoordinatorID, r.SessionKey, r.UpdatedAt = 1, s.CoordinatorID, s.SessionKey, time.Now().UTC()
	if err = json.NewEncoder(f).Encode(r); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = unix.Renameat(fd, tmp, fd, name); err != nil {
		return err
	}
	return dir.Sync()
}

func (s Store) Delete(id string) error {
	dir, err := s.sessionDir(id, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	name := id + ".json"
	if err := checkDestination(dir, name); err != nil {
		return err
	}
	if err := unix.Unlinkat(int(dir.Fd()), name, 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return dir.Sync()
}

func (s Store) ListByIssue(id string) ([]Record, error) {
	if !validID(id) {
		return nil, errors.New("invalid issue UUID")
	}
	dir, err := s.directory("", false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var records []Record
	for _, entry := range entries {
		if !safeKey.MatchString(entry.Name()) {
			continue
		}
		s.SessionKey = entry.Name()
		r, err := s.Load(id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

// ErrSkippedRecords indicates a successful directory scan with individual
// record failures. Other scan errors invalidate the entire result.
var ErrSkippedRecords = errors.New("skipped unreadable session records")

// ListSession returns snapshots from this session only. Reload under Lock
// before using a credential, since adoption or finalization may race a scan.
func (s Store) ListSession() ([]Record, error) {
	if s.SessionKey == "" {
		return nil, errors.New("missing session key")
	}
	dir, err := s.directory(s.SessionKey, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var records []Record
	var failures []error
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !validID(id) {
			continue
		}
		r, err := s.loadRecord(dir, id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		records = append(records, r)
	}
	if len(failures) > 0 {
		return records, errors.Join(ErrSkippedRecords, errors.Join(failures...))
	}
	return records, nil
}
