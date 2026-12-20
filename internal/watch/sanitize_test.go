package watch

import (
	"testing"
	"unicode/utf8"
)

func TestSanitizeDisplayText(t *testing.T) {
	tests := []struct {
		input, single, multi string
	}{
		{"a\r\nb\rc\td\x7f\x85語\u061c\u200e\u200f\u202e\u2066", "a b c d  語", "a\nb\ncd語"},
		{"a\x1b[2Jb\x1b]52;c;secret\ac", "abc", "abc"},
		{"x\x1bPpayload\x1b\\\x1b_X\x1b\\\x1b^Y\x1b\\\x1bXZ\x1b\\\x1b(Bz", "xz", "xz"},
		{"a\u009b31mb\x9dsecret\u009cc\x90private\x9cd", "abcd", "abcd"},
		{"a\x1b[1;2", "a", "a"},
		{"a\x1b]52;secret", "a", "a"},
		{"a\x1b[1\x1b]52;secret", "a", "a"},
	}
	for _, tc := range tests {
		if got := singleLine(tc.input); got != tc.single {
			t.Errorf("singleLine(%q) = %q, want %q", tc.input, got, tc.single)
		}
		if got := multiline(tc.input); got != tc.multi {
			t.Errorf("multiline(%q) = %q, want %q", tc.input, got, tc.multi)
		}
	}
}

func FuzzSanitizeDisplayText(f *testing.F) {
	for _, seed := range []string{
		"wide 🧪 語\r\nnext", "\x1b[31mred\x1b[0m", "\x1b[1;3",
		"before\x1b]52;c;hidden\aafter", "\x1b]unterminated",
		"before\x1bPpayload\x1b\\after", "\x1b_X\x1b\\\x1b^Y\x1b\\\x1bXZ\x1b\\",
		"\x00\x7f\x8f\u009bX\u200e\u202e\u2067", "\xff\x9c",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		for _, multi := range []bool{false, true} {
			out := sanitizeDisplayText(input, multi)
			if !utf8.ValidString(out) {
				t.Fatalf("invalid UTF-8: %q", out)
			}
			for _, r := range out {
				if r == '\n' && multi {
					continue
				}
				if r < 0x20 || r >= 0x7f && r <= 0x9f || bidiControl(r) {
					t.Fatalf("unsafe rune U+%04X in %q", r, out)
				}
			}
			if sanitizeDisplayText(out, multi) != out {
				t.Fatalf("sanitizer changed already safe output %q", out)
			}
		}
	})
}
