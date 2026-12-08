package config

import "testing"

func TestMaxAutoAttempts(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      int
		invalid   bool
	}{
		{"default", "", 3, false},
		{"disabled", "0", 0, false},
		{"positive", "7", 7, false},
		{"trimmed", " 2 ", 2, false},
		{"negative", "-1", 0, true},
		{"fraction", "2.5", 0, true},
		{"unrecognized", "off", 0, true},
		{"overflow", "999999999999999999999999999999", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DIBS_MAX_AUTO_ATTEMPTS", tc.raw)
			direct, directErr := ParseMaxAutoAttempts(tc.raw)
			got, err := MaxAutoAttempts()
			if got != tc.want || got != direct || (err != nil) != tc.invalid || (directErr != nil) != tc.invalid {
				t.Fatalf("direct=(%d, %v) env=(%d, %v), want %d invalid=%v", direct, directErr, got, err, tc.want, tc.invalid)
			}
		})
	}
}
