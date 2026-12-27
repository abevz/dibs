package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	revision = "e2e0000000000000000000000000000000000000"
	timeout  = 10 * time.Second
)

var binDir string

func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) int {
	var err error
	binDir, err = os.MkdirTemp("", "dibs-e2e-bin-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(binDir)

	build := exec.Command("go", "build", "-buildvcs=false", "-ldflags",
		"-X github.com/abevz/dibs/internal/build.Revision="+revision, "-o", binDir,
		"./cmd/dibsd", "./cmd/dibs", "./cmd/dibs-tui", "./cmd/dibs-mcp", "./internal/e2e/testdata/gh")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "GOPROXY=off")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build E2E binaries:", err)
		return 1
	}
	// The CLI can autostart a sibling named dibsd. Only the harness owns
	// daemon processes, including when a test deliberately crashes one.
	if err := os.Rename(filepath.Join(binDir, "dibsd"), filepath.Join(binDir, "dibsd-test")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

type Harness struct {
	t               *testing.T
	Dir, DB, Socket string
	daemon          *exec.Cmd
	exited          chan error
	log             bytes.Buffer
}

func NewHarness(t *testing.T) *Harness {
	t.Helper()
	root := t.TempDir()
	if len(filepath.Join(root, "dibsd.sock")) > 95 {
		short, err := os.MkdirTemp("/tmp", "dibs-e2e-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(short); err != nil {
				t.Error(err)
			}
		})
		root = short
	}
	h := &Harness{t: t, Dir: root, DB: filepath.Join(root, "dibs.db"), Socket: filepath.Join(root, "dibsd.sock")}
	t.Cleanup(func() {
		h.StopDaemon()
		if t.Failed() {
			t.Logf("dibsd log:\n%s", h.log.String())
		}
	})
	return h
}

func (h *Harness) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, name), args...)
	cmd.Dir = h.Dir
	if name == "dibs" {
		// Give issue run time to stop its separate child process group.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 6 * time.Second
	}
	// Use an allowlist so credentials, legacy AF_* settings and user
	// configuration cannot leak into clients or issue run children.
	cmd.Env = []string{
		"PATH=" + binDir + ":/usr/bin:/bin",
		"HOME=" + h.Dir,
		"TMPDIR=" + h.Dir,
		"XDG_STATE_HOME=" + filepath.Join(h.Dir, "state"),
		"XDG_DATA_HOME=" + filepath.Join(h.Dir, "data"),
		"XDG_CACHE_HOME=" + filepath.Join(h.Dir, "cache"),
		"DIBS_DB=" + h.DB,
		"DIBS_SOCKET=" + h.Socket,
		"DIBS_ACTOR=tester",
		"DIBS_NO_UPDATE_NOTIFIER=1",
	}
	return cmd
}

func (h *Harness) StartDaemon(extraEnv ...string) {
	h.t.Helper()
	if h.daemon != nil {
		h.t.Fatal("dibsd already started")
	}
	cmd := h.command(context.Background(), "dibsd-test")
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdout, cmd.Stderr = &h.log, &h.log
	if err := cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	h.daemon = cmd
	exited := make(chan error, 1)
	h.exited = exited
	go func() { exited <- cmd.Wait() }()
	h.WaitHealthy()
}

func (h *Harness) WaitHealthy() {
	h.t.Helper()
	if h.daemon == nil {
		h.t.Fatal("dibsd not started")
	}
	ctx, cancel := context.WithTimeout(h.t.Context(), timeout)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		cmd := h.command(ctx, "dibs", "health", "--json")
		out, err := cmd.Output()
		if err == nil {
			var health struct {
				Status, Revision string
				DB               string `json:"db_path"`
			}
			if json.Unmarshal(out, &health) != nil || health.Status != "ok" || health.DB != h.DB || health.Revision != revision {
				h.t.Fatalf("unexpected daemon health: %s", out)
			}
			return
		}
		select {
		case exit := <-h.exited:
			h.daemon = nil
			h.t.Fatalf("dibsd exited before ready: %v", exit)
		case <-ctx.Done():
			h.t.Fatalf("waiting for dibsd: %v (last health check: %v)", ctx.Err(), err)
		case <-tick.C:
		}
	}
}

func (h *Harness) StopDaemon() {
	h.t.Helper()
	h.stop(syscall.SIGTERM)
}

func (h *Harness) KillDaemon() {
	h.t.Helper()
	h.stop(syscall.SIGKILL)
}

func (h *Harness) stop(signal syscall.Signal) {
	h.t.Helper()
	if h.daemon == nil {
		return
	}
	p := h.daemon.Process
	h.daemon = nil
	if err := p.Signal(signal); err != nil {
		h.t.Errorf("signal dibsd: %v", err)
	}
	select {
	case err := <-h.exited:
		var exit *exec.ExitError
		if signal == syscall.SIGKILL && errors.As(err, &exit) && exit.Sys().(syscall.WaitStatus).Signal() == signal {
			return
		}
		if err != nil || signal == syscall.SIGKILL {
			h.t.Errorf("dibsd after %s: %v", signal, err)
		}
	case <-time.After(timeout):
		_ = p.Kill()
		<-h.exited
		h.t.Errorf("dibsd did not exit after %s", signal)
	}
}

func (h *Harness) RestartDaemon(extraEnv ...string) {
	h.t.Helper()
	h.StopDaemon()
	h.StartDaemon(extraEnv...)
}

type CLIResult struct {
	Stdout, Stderr string
	Code           int
}

func (r CLIResult) RequireSuccess(t *testing.T) {
	t.Helper()
	if r.Code != 0 {
		t.Fatalf("dibs exit %d: %s", r.Code, r.Stderr)
	}
}

func (h *Harness) RunCLI(args ...string) CLIResult {
	h.t.Helper()
	return h.run(nil, nil, args)
}

func (h *Harness) RunCLIWithEnv(env []string, args ...string) CLIResult {
	h.t.Helper()
	return h.run(env, nil, args)
}

func (h *Harness) RunCLIWithInput(input string, args ...string) CLIResult {
	h.t.Helper()
	return h.run(nil, strings.NewReader(input), args)
}

func (h *Harness) run(env []string, input io.Reader, args []string) CLIResult {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), timeout)
	defer cancel()
	cmd := h.command(ctx, "dibs", args...)
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		h.t.Fatalf("dibs: %v", ctx.Err())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		h.t.Fatal(err)
	}
	return CLIResult{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

func (h *Harness) RunCLIJSON(dst any, args ...string) {
	h.t.Helper()
	r := h.RunCLI(append([]string{"--json"}, args...)...)
	r.RequireSuccess(h.t)
	if err := json.Unmarshal([]byte(r.Stdout), dst); err != nil {
		h.t.Fatalf("dibs JSON: %v", err)
	}
}

func (h *Harness) SeedProject(key string) {
	h.t.Helper()
	h.RunCLI("project", "add", "--key", key, "--name", "Test project").RequireSuccess(h.t)
}

func (h *Harness) CreateIssue(project, title string, extra ...string) string {
	h.t.Helper()
	var issue struct {
		ShortID string `json:"short_id"`
	}
	args := []string{"issue", "create", "--project", project, "--scope-kind", "project", "--title", title}
	h.RunCLIJSON(&issue, append(args, extra...)...)
	if issue.ShortID == "" {
		h.t.Fatal("missing short_id")
	}
	return issue.ShortID
}
