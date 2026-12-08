// Package runoutput captures bounded, redacted diagnostics for failed runs.
package runoutput

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultMaxStreamBytes = 2048
	DefaultMaxStreamLines = 40
	redactionLookbehind   = 512
)

type RedactFunc func(string) string

// TailBuffer is a fixed-capacity ring. The extra bytes preserve context for
// redaction before imposing the final output limit.
type TailBuffer struct {
	mu        sync.Mutex
	data      []byte
	next      int
	size      int
	truncated bool
}

func NewTailBuffer(maxBytes int) *TailBuffer {
	return &TailBuffer{data: make([]byte, max(0, maxBytes)+redactionLookbehind)}
}

func (b *TailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	n := len(p)
	capacity := len(b.data)
	if n >= capacity {
		b.truncated = b.truncated || b.size > 0 || n > capacity
		copy(b.data, p[n-capacity:])
		b.size, b.next = capacity, 0
		return n, nil
	}

	b.truncated = b.truncated || n > capacity-b.size
	copied := copy(b.data[b.next:], p)
	copy(b.data, p[copied:])
	b.next = (b.next + n) % capacity
	b.size = min(capacity, b.size+n)
	return n, nil
}

// Snapshot returns a chronological copy independent of subsequent writes.
func (b *TailBuffer) Snapshot() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.size == 0 {
		return nil, b.truncated
	}
	start := (b.next + len(b.data) - b.size) % len(b.data)
	data := make([]byte, b.size)
	copied := copy(data, b.data[start:])
	copy(data[copied:], b.data[:b.next])
	return data, b.truncated
}

type labeledSecret struct {
	label string
	value string
}

func orderedSecrets(secrets map[string]string) []labeledSecret {
	// This list is normally the two tokens. Keep longest matches first and
	// use the label as the tie-breaker, regardless of map iteration order.
	ordered := make([]labeledSecret, 0, len(secrets))
	for label, value := range secrets {
		if value == "" {
			continue
		}
		i := len(ordered)
		ordered = append(ordered, labeledSecret{})
		for i > 0 {
			prev := ordered[i-1]
			if len(prev.value) > len(value) || (len(prev.value) == len(value) && prev.label < label) {
				break
			}
			ordered[i] = prev
			i--
		}
		ordered[i] = labeledSecret{label: label, value: value}
	}
	return ordered
}

func (s labeledSecret) marker() string {
	return "[REDACTED:" + s.label + "]"
}

func RedactSecrets(text string, secrets map[string]string, extra ...RedactFunc) string {
	return redact(text, orderedSecrets(secrets), false, extra)
}

func redact(text string, secrets []labeledSecret, atCut bool, extra []RedactFunc) string {
	if atCut {
		text = redactLeadingFragment(text, secrets)
	}
	text = redactLiterals(text, secrets)
	for _, f := range extra {
		if f != nil {
			text = f(text)
		}
	}
	clean := normalizeText(text)
	if clean != text {
		// Dropping controls can join pieces into a literal token.
		if atCut {
			clean = redactLeadingFragment(clean, secrets)
		}
		return redactLiterals(clean, secrets)
	}
	return clean
}

func redactLiterals(text string, secrets []labeledSecret) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret.value, secret.marker())
	}
	return text
}

func redactLeadingFragment(text string, secrets []labeledSecret) string {
	var length int
	var match labeledSecret
	for _, secret := range secrets {
		if strings.HasPrefix(text, secret.value) {
			continue // The literal pass handles an intact token.
		}
		for n := min(len(text), len(secret.value)-1); n >= max(8, length+1); n-- {
			if strings.HasPrefix(text, secret.value[len(secret.value)-n:]) ||
				strings.HasPrefix(text, secret.value[:n]) {
				length, match = n, secret
				break
			}
		}
	}
	if length == 0 {
		return text
	}
	return match.marker() + text[length:]
}

func normalizeText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ToValidUTF8(text, "?")
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func CompileRedactRegex(pattern string) (RedactFunc, error) {
	if strings.TrimSpace(pattern) == "" {
		return nil, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return func(s string) string { return re.ReplaceAllString(s, "[REDACTED]") }, nil
}

// TrimTail applies the output budgets to text that has already been redacted.
func TrimTail(text string, wasTruncated bool, maxBytes, maxLines int) (trimmed string, truncated bool) {
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	if text == "" || maxBytes <= 0 || maxLines <= 0 {
		return "", false
	}
	truncated = wasTruncated
	end := len(text)
	for range maxLines {
		end = strings.LastIndexByte(text[:end], '\n')
		if end < 0 {
			break
		}
	}
	if end >= 0 {
		text = text[end+1:]
		truncated = true
	}

	if start := len(text) - maxBytes; start > 0 {
		for start < len(text) && !utf8.RuneStart(text[start]) {
			start++
		}
		text = text[start:]
		truncated = true
	}
	if text == "" {
		return "", false
	}
	return text, truncated
}

func FormatFailureTail(exitCode int, stdout, stderr *TailBuffer, maxBytes, maxLines int, secrets map[string]string, extra ...RedactFunc) string {
	ordered := orderedSecrets(secrets)
	var output bytes.Buffer
	for _, stream := range []struct {
		name string
		buf  *TailBuffer
	}{{"stdout", stdout}, {"stderr", stderr}} {
		if stream.buf == nil {
			continue
		}
		data, dropped := stream.buf.Snapshot()
		if len(data) == 0 {
			continue
		}
		text, truncated := TrimTail(redact(string(data), ordered, dropped, extra), dropped, maxBytes, maxLines)
		if text == "" {
			continue
		}
		if output.Len() == 0 {
			fmt.Fprintf(&output, "Output tail (exit %d):", exitCode)
		}
		label := stream.name
		if truncated {
			label += " (truncated)"
		}
		fmt.Fprintf(&output, "\n--- %s ---\n%s", label, text)
	}
	return output.String()
}
