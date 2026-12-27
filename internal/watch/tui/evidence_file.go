package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
)

const (
	sniffLimit   = 4 << 10
	previewLimit = 256 << 10
)

type evidencePreview struct {
	target    evidenceTarget
	text      string
	truncated bool
	lines     []string
}

type evidenceFileMsg struct {
	gen      uint64
	target   evidenceTarget
	preview  *evidencePreview
	feedback string
}

func openExternal(path string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	// Nil stdio connects all three streams to the null device.
	cmd := exec.Command(name, path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (m *Model) openEvidence(external bool) tea.Cmd {
	items, index := m.evidenceSelection()
	if len(items) == 0 {
		if m.preview != nil {
			m.showFeedback("Refreshing evidence…")
		}
		return nil
	}
	target := items[index].target
	gen, opener := m.requestGen, m.opener
	return func() tea.Msg {
		msg := evidenceFileMsg{gen: gen, target: target}
		preview, err := target.open(external, opener)
		switch {
		case err != nil:
			msg.feedback = singleLine(err.Error())
		case preview != nil:
			msg.preview = preview
		default:
			msg.feedback = "Opened " + singleLine(filepath.Base(target.path))
		}
		return msg
	}
}

func (t evidenceTarget) open(external bool, opener func(string) error) (*evidencePreview, error) {
	switch {
	case t.pruned:
		return nil, errors.New("Evidence has been pruned")
	case t.linked && !filepath.IsAbs(t.path):
		return nil, errors.New("Artifact path is repository-relative; copy with y")
	case !filepath.IsAbs(t.path):
		return nil, errors.New("Evidence path must be absolute")
	case singleLine(t.path) != t.path:
		return nil, errors.New("Unsafe file path")
	}
	info, err := os.Lstat(t.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, errors.New("File not found")
	case err != nil:
		return nil, fmt.Errorf("Cannot check file: %w", err)
	case info.Mode()&os.ModeSymlink != 0:
		return nil, errors.New("Cannot open a symlink")
	case !info.Mode().IsRegular():
		return nil, errors.New("Not a regular file")
	}
	if !external {
		preview, err := t.readPreview(info)
		if err != nil || preview != nil {
			return preview, err
		}
		// The path may have been replaced during the sniff.
		if current, err := os.Lstat(t.path); err != nil || !os.SameFile(info, current) {
			return nil, errors.New("File changed before opening")
		}
	}
	if err := opener(t.path); err != nil {
		return nil, fmt.Errorf("Open failed: %w", err)
	}
	return nil, nil
}

func (t evidenceTarget) readPreview(info os.FileInfo) (*evidencePreview, error) {
	// Refuse a swapped symlink or FIFO and verify identity before reading.
	f, err := os.OpenFile(t.path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("Cannot read file: %w", err)
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return nil, errors.New("File changed before reading")
	}
	var content bytes.Buffer
	if _, err := content.ReadFrom(io.LimitReader(f, sniffLimit)); err != nil {
		return nil, fmt.Errorf("Cannot read file: %w", err)
	}
	if !t.isText(content.Bytes(), current.Size() > sniffLimit) {
		return nil, nil
	}
	if _, err := content.ReadFrom(io.LimitReader(f, int64(previewLimit-content.Len()))); err != nil {
		return nil, fmt.Errorf("Cannot read file: %w", err)
	}
	return &evidencePreview{
		target: t, text: multiline(content.String()), truncated: current.Size() > previewLimit,
	}, nil
}

func (t evidenceTarget) isText(sample []byte, more bool) bool {
	// A valid multibyte rune may straddle the sniff boundary.
	if more && len(sample) == sniffLimit {
		i := len(sample) - 1
		for i > 0 && !utf8.RuneStart(sample[i]) {
			i--
		}
		if !utf8.FullRune(sample[i:]) {
			sample = sample[:i]
		}
	}
	if !utf8.Valid(sample) || bytes.IndexByte(sample, 0) >= 0 || bytes.HasPrefix(sample, []byte("%PDF-")) {
		return false
	}
	switch strings.ToLower(filepath.Ext(t.path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".pdf":
		return false
	case ".md", ".txt", ".json", ".log", ".yaml", ".yml":
		return true
	}
	switch strings.ToLower(t.kind) {
	case "log", "review":
		return true
	case "screenshot", "image", "pdf", "binary":
		return false
	}
	// For unlabelled files, also reject binary control bytes.
	for _, b := range sample {
		if b < 0x20 && !strings.ContainsRune("\a\b\t\n\v\f\r\x1b", rune(b)) {
			return false
		}
	}
	return true
}

func (m *Model) layoutPreview() {
	p := m.preview
	width := max(1, m.geometry().detailWidth-2)
	title := "Preview: " + m.display(singleLine(filepath.Base(p.target.path)))
	p.lines = []string{m.styles.title.Render(ansi.Truncate(title, width, "…"))}
	if p.truncated {
		p.lines = append(p.lines, m.styles.warning.Render("Truncated at 256 KiB"))
	}
	p.lines = append(p.lines, strings.Split(ansi.Hardwrap(m.display(p.text), width, true), "\n")...)
}
