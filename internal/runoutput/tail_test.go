package runoutput

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestTailBufferBoundedAndChronological(t *testing.T) {
	b := NewTailBuffer(DefaultMaxStreamBytes)
	large := bytes.Repeat([]byte("previous output\n"), 300000)
	if n, err := b.Write(large); n != len(large) || err != nil {
		t.Fatalf("large write=(%d, %v)", n, err)
	}
	for i := range 300 {
		line := fmt.Sprintf("line %03d\n", i)
		if n, err := b.Write([]byte(line)); n != len(line) || err != nil {
			t.Fatalf("write %d=(%d, %v)", i, n, err)
		}
	}
	data, truncated := b.Snapshot()
	if !truncated || len(data) != DefaultMaxStreamBytes+redactionLookbehind ||
		cap(b.data) != DefaultMaxStreamBytes+redactionLookbehind || !bytes.HasSuffix(data, []byte("line 298\nline 299\n")) {
		t.Fatalf("snapshot: size=%d capacity=%d truncated=%v end=%q", len(data), cap(b.data), truncated, data[max(0, len(data)-18):])
	}
	data[len(data)-1] = '!'
	after, _ := b.Snapshot()
	if !bytes.HasSuffix(after, []byte("line 299\n")) {
		t.Fatal("snapshot shares the ring storage")
	}

	out := FormatFailureTail(7, b, nil, DefaultMaxStreamBytes, DefaultMaxStreamLines, nil)
	_, body, found := strings.Cut(out, "--- stdout (truncated) ---\n")
	if !found || len(body) > DefaultMaxStreamBytes || strings.Count(body, "\n")+1 != DefaultMaxStreamLines ||
		!strings.HasPrefix(body, "line 260\n") || !strings.HasSuffix(body, "line 299") {
		t.Fatalf("wrong retained lines or marker: %q", out)
	}
}

func TestTailBufferFullThenWrapped(t *testing.T) {
	b := NewTailBuffer(4)
	first := bytes.Repeat([]byte("a"), 4+redactionLookbehind)
	copy(first, "old!")
	b.Write(first)
	data, truncated := b.Snapshot()
	if truncated || !bytes.Equal(data, first) {
		t.Fatal("exact fit should preserve all bytes without truncation")
	}
	b.Write([]byte("end"))
	data, truncated = b.Snapshot()
	want := append(bytes.Clone(first[3:]), []byte("end")...)
	if !truncated || !bytes.Equal(data, want) {
		t.Fatal("writes around the end of the ring lost chronological order")
	}
}

func TestTailBufferConcurrentSnapshotsAndWrites(t *testing.T) {
	b := NewTailBuffer(8)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 200 {
				b.Write([]byte("aaaa"))
				b.Snapshot()
			}
		})
	}
	group.Wait()
	got, truncated := b.Snapshot()
	if !truncated || len(got) != 8+redactionLookbehind || bytes.Count(got, []byte("a")) != len(got) {
		t.Fatalf("unexpected concurrent snapshot: len=%d truncated=%v", len(got), truncated)
	}
}

func TestTrimTailUTF8AndWhitespace(t *testing.T) {
	for _, tc := range []struct {
		name, input, want  string
		bytes, lines       int
		dropped, truncated bool
	}{
		{"empty after whitespace", " \n\t ", "", 6, 8, true, false},
		{"preserve indentation", "  useful\n\n  ", "  useful", 80, 8, false, false},
		{"line cap", "first\nsecond\nthird", "second\nthird", 80, 2, false, true},
		{"rune boundary", "x界é✓", "é✓", 6, 8, false, true},
		{"too small for final rune", "界", "", 2, 8, false, false},
		{"retain truncation state", "tail", "tail", 40, 4, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, truncated := TrimTail(tc.input, tc.dropped, tc.bytes, tc.lines)
			if got != tc.want || truncated != tc.truncated || !utf8.ValidString(got) || len(got) > tc.bytes {
				t.Fatalf("TrimTail=%q, %v, want %q, %v", got, truncated, tc.want, tc.truncated)
			}
		})
	}
}

func TestRedactSecretsIsDeterministicAndSanitizesControls(t *testing.T) {
	secrets := map[string]string{
		"DIBS_LEASE_TOKEN": "fixture-long-token", "DIBS_OPERATOR_TOKEN": "fixture",
		"ALIAS": "another-key", "SECOND_ALIAS": "another-key", "EMPTY": "",
	}
	input := "x\r\n\tfixture-long-token fixture-long-token\rother fixture\x00\x1b\x7f\xff another-key"
	want := "x\n\t[REDACTED:DIBS_LEASE_TOKEN] [REDACTED:DIBS_LEASE_TOKEN]\nother [REDACTED:DIBS_OPERATOR_TOKEN]? [REDACTED:ALIAS]"
	for range 10 {
		if got := RedactSecrets(input, secrets, nil); got != want || !utf8.ValidString(got) {
			t.Fatalf("redacted=%q, want %q", got, want)
		}
	}

	// A longer match takes priority even when a shorter overlapping value
	// starts earlier in the text.
	overlapping := map[string]string{"SHORT": "abcd", "LONG": "bcdefgh"}
	if got := RedactSecrets("abcdefgh", overlapping); got != "a[REDACTED:LONG]" {
		t.Fatalf("shorter token split a longer match: %q", got)
	}

	// Removing a control must never reconstruct a token in the stored text.
	if got := RedactSecrets("fixture-long-\x00token", map[string]string{"DIBS_LEASE_TOKEN": "fixture-long-token"}); got != "[REDACTED:DIBS_LEASE_TOKEN]" {
		t.Fatalf("normalization exposed a token: %q", got)
	}
}

func TestCompileRedactRegex(t *testing.T) {
	re, err := CompileRedactRegex(`custom=[a-z0-9]+`)
	if err != nil || RedactSecrets("custom=abc123 other", nil, re) != "[REDACTED] other" {
		t.Fatalf("custom redactor failed: %v", err)
	}
	if invalid, err := CompileRedactRegex("["); invalid != nil || err == nil {
		t.Fatal("invalid regex was accepted")
	}
	if empty, err := CompileRedactRegex(" \t "); empty != nil || err != nil {
		t.Fatalf("blank regex was not a no-op: %v", err)
	}
}

func TestFormatFailureTailRedactsBothStreamsBeforeTrimming(t *testing.T) {
	const token = "fixture-secret-lease-value"
	const bearer = "fixture-secret-operator-value"
	secrets := map[string]string{"DIBS_LEASE_TOKEN": token, "DIBS_OPERATOR_TOKEN": bearer}
	stdout, stderr := NewTailBuffer(128), NewTailBuffer(128)
	stdout.Write([]byte(strings.Repeat("x", 4000) + "\n"))
	for _, part := range []string{"good ", token[:12], token[12:], " repeat ", token, "\n"} {
		stdout.Write([]byte(part))
	}
	stderr.Write([]byte("error " + token + " operator " + bearer))
	got := FormatFailureTail(7, stdout, stderr, 128, 1, secrets)
	want := "Output tail (exit 7):\n--- stdout (truncated) ---\ngood [REDACTED:DIBS_LEASE_TOKEN] repeat [REDACTED:DIBS_LEASE_TOKEN]" +
		"\n--- stderr ---\nerror [REDACTED:DIBS_LEASE_TOKEN] operator [REDACTED:DIBS_OPERATOR_TOKEN]"
	if got != want {
		t.Fatalf("formatted tail=%q, want %q", got, want)
	}

	// A byte cap through the middle of a literal token must only cut an
	// already redacted marker. A suffix of the raw token must not survive.
	cut := FormatFailureTail(7, nil, stderr, 14, 40, secrets)
	if strings.Contains(cut, bearer[len(bearer)-14:]) || !strings.Contains(cut, "--- stderr (truncated) ---") {
		t.Fatalf("trim exposed a raw token suffix: %q", cut)
	}
}

func TestFormatFailureTailRedactsPartialTokenAtRetainedEdge(t *testing.T) {
	const token = "fixture-secret-lease-value-for-boundary"
	const maxBytes = 80
	secrets := map[string]string{"DIBS_LEASE_TOKEN": token}
	for _, tc := range []struct{ name, redacted, discarded string }{
		{"suffix", token[10:], token[:10]},
		{"prefix", token[:10], "already discarded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout := NewTailBuffer(maxBytes)
			// Controls make the initial retained fragment visible even after
			// trimming away the 512-byte lookbehind.
			padding := maxBytes + redactionLookbehind - len(tc.redacted) - len("\nlast line")
			stdout.Write([]byte(tc.discarded + tc.redacted + strings.Repeat("\x00", padding) + "\nlast line"))
			got := FormatFailureTail(1, stdout, nil, maxBytes, 40, secrets)
			if strings.Contains(got, tc.redacted) ||
				!strings.Contains(got, "--- stdout (truncated) ---\n[REDACTED:DIBS_LEASE_TOKEN]\nlast line") {
				t.Fatalf("unsafe retained edge: %q", got)
			}
		})
	}
}

func TestFormatFailureTailOmitsEmptyStreams(t *testing.T) {
	for _, tc := range []struct{ name, out, err, want string }{
		{"both", "out", "err", "Output tail (exit 1):\n--- stdout ---\nout\n--- stderr ---\nerr"},
		{"stdout only", "out \n", "\t ", "Output tail (exit 1):\n--- stdout ---\nout"},
		{"stderr only", "", "err", "Output tail (exit 1):\n--- stderr ---\nerr"},
		{"neither", "\n\x00\n", "\t  \n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout := NewTailBuffer(DefaultMaxStreamBytes)
			stderr := NewTailBuffer(DefaultMaxStreamBytes)
			stdout.Write([]byte(tc.out))
			stderr.Write([]byte(tc.err))
			got := FormatFailureTail(1, stdout, stderr, DefaultMaxStreamBytes, DefaultMaxStreamLines, nil)
			if got != tc.want {
				t.Fatalf("formatted tail=%q, want %q", got, tc.want)
			}
		})
	}
}
