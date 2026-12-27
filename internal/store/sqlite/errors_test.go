package sqlite

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abevz/dibs/internal/core"
	"github.com/abevz/dibs/internal/store"
	"github.com/abevz/dibs/migrations"
	sqliteDriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestStoreBusy(t *testing.T) {
	ctx := t.Context()
	// A rollback journal lets a reader block COMMIT independently of BEGIN.
	path := filepath.Join(t.TempDir(), "busy.db")
	open := func() *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(ON)&_txlock=immediate")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(1)
		return db
	}
	db, other := open(), open()
	if err := Migrate(ctx, db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	st := NewStore(db)
	if _, err := st.CreateProject(ctx, "test", "Test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, "test", "Test", ""); !errors.Is(err, store.ErrUniqueConstraint) || errors.Is(err, store.ErrBusy) {
		t.Errorf("duplicate project error = %v", err)
	}

	t.Run("exclusive lock", func(t *testing.T) {
		if _, err := other.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
			t.Fatal(err)
		}
		defer other.ExecContext(ctx, "ROLLBACK")
		_, err := st.ListProjects(ctx)
		checkBusy(t, err, "list projects")
		_, err = st.CreateProject(ctx, "second", "Second", "")
		checkBusy(t, err, "insert project")
		_, err = st.CreateIssue(ctx, "test", core.CreateIssueRequest{ScopeKind: "project", Title: "Busy"})
		checkBusy(t, err, "begin")
		_, err = st.ReapOperations(ctx, time.Now(), 10)
		checkBusy(t, err, "scrub expired operations")
	})
	t.Run("commit", func(t *testing.T) {
		rows, err := other.QueryContext(ctx, "SELECT id FROM projects")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if !rows.Next() {
			t.Fatalf("expected project row: %v", rows.Err())
		}
		_, _, err = st.CreateRepo(ctx, "test", core.CreateRepoRequest{LogicalName: "repo", CanonicalGitDir: "/repo"})
		checkBusy(t, err, "commit tx")
	})
}

func checkBusy(t *testing.T, err error, phase string) {
	t.Helper()
	var driverErr *sqliteDriver.Error
	if !errors.Is(err, store.ErrBusy) || !errors.As(err, &driverErr) || driverErr.Code()&0xff != sqlite3.SQLITE_BUSY || !strings.Contains(err.Error(), phase) {
		t.Errorf("want ErrBusy with SQLite cause at %q, got %v", phase, err)
	}
}

func TestLockedCursorIsBusy(t *testing.T) {
	db := newTestDB(t)
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, "SELECT name FROM _migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("expected migration row: %v", rows.Err())
	}
	// SQLite refuses a schema change while this connection holds a cursor.
	_, err = conn.ExecContext(ctx, "DROP TABLE _migrations")
	var driverErr *sqliteDriver.Error
	if !errors.As(err, &driverErr) || driverErr.Code()&0xff != sqlite3.SQLITE_LOCKED {
		t.Fatalf("expected SQLITE_LOCKED, got %v", err)
	}
	classifyError(&err)
	if !errors.Is(err, store.ErrBusy) {
		t.Errorf("expected ErrBusy, got %v", err)
	}
}
