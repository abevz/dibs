//go:build linux

package e2e

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type PTY struct {
	Master *os.File
	cmd    *exec.Cmd
	err    error
}

// StartPTY returns a live master for interactive input. Leaving it open
// without writing simulates an idle terminal. Wait also runs at cleanup.
func (h *Harness) StartPTY(env []string, args ...string) *PTY {
	t := h.t
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	master := os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { master.Close() })
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	if err := master.SetDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	cmd := h.command(ctx, "dibs", args...)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &PTY{Master: master, cmd: cmd}
	t.Cleanup(func() {
		if p.cmd != nil {
			cancel()
			_ = p.Wait()
		}
	})
	return p
}

func (p *PTY) Wait() error {
	if p.cmd != nil {
		p.err = p.cmd.Wait()
		p.cmd = nil
	}
	return p.err
}

func TestIssueRunPTY(t *testing.T) {
	t.Parallel()
	h, id := seeded(t)
	// Keep the master idle. Reading to EOF must succeed without terminal input.
	p := h.StartPTY([]string{"TERM=dumb"}, "issue", "run", id, "--note", "Checked stdin", "--", "sh", "-c", "test ! -t 0 && cat >/dev/null && echo stdin=eof")
	lines := bufio.NewScanner(p.Master)
	seen := false
	for lines.Scan() {
		if strings.TrimSpace(lines.Text()) == "stdin=eof" {
			seen = true
			break
		}
	}
	if !seen {
		t.Fatalf("child did not reach EOF on non-terminal stdin: %v", lines.Err())
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	h.requireDone(id)
}
