package core

import "testing"

func TestValidateHandoffRequest(t *testing.T) {
	for _, note := range []string{"", " \t\n"} {
		if err := ValidateHandoffRequest(HandoffRequest{Note: note}); err == nil {
			t.Errorf("accepted blank handoff %q", note)
		}
	}
	for _, note := range []string{"Next: run migrations", "HANDOFF: Next: run migrations"} {
		if err := ValidateHandoffRequest(HandoffRequest{Note: note}); err != nil {
			t.Errorf("rejected handoff %q: %v", note, err)
		}
	}
}

func TestNormalizeHandoffNote(t *testing.T) {
	for _, tc := range []struct{ note, want string }{
		{" \t\n", ""},
		{"  Next: run migrations\n", "HANDOFF: Next: run migrations"},
		{"\tHANDOFF: Next: run migrations  ", "HANDOFF: Next: run migrations"},
		{"HANDOFF:legacy", "HANDOFF:legacy"},
		{"Check HANDOFF: details", "HANDOFF: Check HANDOFF: details"},
	} {
		if got := NormalizeHandoffNote(tc.note); got != tc.want {
			t.Errorf("NormalizeHandoffNote(%q) = %q, want %q", tc.note, got, tc.want)
		}
	}
}
