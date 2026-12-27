//go:build linux

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// The harness builds ordinary executables even under go test -race.
// Run serially so other parallel E2E cases do not compete for the CPU.
func TestIssueGetUnresponsiveTTY(t *testing.T) {
	h, id := seeded(t)
	limit := 50 * time.Millisecond
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				// Allow scheduling delays under concurrent race-instrumented suites.
				limit = 250 * time.Millisecond
			}
		}
	}
	var times []time.Duration
	for range 100 {
		start := time.Now()
		p := h.StartPTY([]string{"TERM=xterm-256color"}, "issue", "get", id)
		// Drain without answering. Linux returns EIO when the slave closes.
		out, err := io.ReadAll(p.Master)
		waitErr := p.Wait()
		elapsed := time.Since(start)
		p.Master.Close()
		if err != nil && !errors.Is(err, syscall.EIO) {
			t.Fatal(err)
		}
		if waitErr != nil || !bytes.Contains(out, []byte(id)) || !bytes.Contains(out, []byte("Verify lifecycle")) {
			t.Fatalf("issue get: %v, output %q", waitErr, out)
		}
		if !utf8.Valid(out) || bytes.ContainsAny(out, "\x1b\u009b\u009d") {
			t.Fatalf("unexpected terminal escape after %s: %q", elapsed, out)
		}
		times = append(times, elapsed)
	}
	slices.Sort(times)
	// Nearest-rank percentiles. Use the median for the startup budget so
	// a single preemption on a shared runner cannot fail the suite.
	t.Logf("100 PTY reads: p50=%s p99=%s max=%s budget=%s", times[49], times[98], times[99], limit)
	if times[49] >= limit || times[99] >= 2*time.Second {
		t.Fatalf("unexpected PTY latency: median %s, p99 %s", times[49], times[98])
	}
}

func TestWatchSnapshots(t *testing.T) {
	h, id := seeded(t)
	text := h.RunCLI("watch", "--once", "--project", "demo")
	text.RequireSuccess(t)
	if !strings.Contains(text.Stdout, "READY (1)") || !strings.Contains(text.Stdout, id) {
		t.Fatalf("watch --once: %q", text.Stdout)
	}
	result := h.RunCLI("watch", "--json", "--project", "demo")
	result.RequireSuccess(t)
	var snapshot struct {
		Project string
		Ready   []struct {
			ShortID string `json:"short_id"`
		}
	}
	if err := json.Unmarshal([]byte(result.Stdout), &snapshot); err != nil || snapshot.Project != "demo" || len(snapshot.Ready) != 1 || snapshot.Ready[0].ShortID != id {
		t.Fatalf("watch --json: %v: %s", err, result.Stdout)
	}
}

func TestTUIStandalone(t *testing.T) {
	h := NewHarness(t)
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	for flag, want := range map[string]string{"--version": "dibs-tui dev (" + revision[:7] + ")", "--help": "Usage: dibs-tui"} {
		out, err := h.command(ctx, "dibs-tui", flag).CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte(want)) {
			t.Fatalf("dibs-tui %s: %v: %q", flag, err, out)
		}
	}
}

func TestWatchInteractive(t *testing.T) {
	h, _ := seeded(t)
	p := h.StartPTY([]string{"TERM=dumb"}, "watch", "--project", "demo", "--as", "reader", "--interval", "3s")
	conn, err := p.Master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var sizeErr error
	if err := conn.Control(func(fd uintptr) {
		sizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 120})
	}); err != nil || sizeErr != nil {
		t.Fatalf("resize PTY: %v %v", err, sizeErr)
	}
	var output bytes.Buffer
	buf := make([]byte, 4096)
	for !strings.Contains(output.String(), "dibs watch  /  demo") {
		n, err := p.Master.Read(buf)
		if err != nil {
			t.Fatalf("waiting for board: %v: %q", err, output.String())
		}
		output.Write(buf[:n])
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	tail, err := io.ReadAll(p.Master)
	if err != nil && !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil || !bytes.Contains(tail, []byte("\x1b[?1049l")) {
		t.Fatalf("board did not restore terminal: %v: %q", err, tail)
	}
}
