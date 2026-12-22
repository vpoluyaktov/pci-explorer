package model

import "testing"

func TestClean(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"plain", "USB Mouse", "USB Mouse"},
		{"escape sequence", "a\x1b[31mred\x07", "a[31mred"},
		{"c1 and bidi", "a\u009bb\u202ec", "abc"},
		{"newlines", "a\nb\tc\n", "a b c"},
		{"invalid utf8", "a\xffb", "a\ufffdb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.in); got != tt.want {
				t.Errorf("Clean(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestStatusString(t *testing.T) {
	for s, want := range map[Status]string{
		StatusOK: "OK", StatusNoDriverNormal: "No driver (normal)",
		StatusNoDriver: "No driver", StatusError: "Kernel errors", Status(9): "Unknown",
	} {
		if got := s.String(); got != want {
			t.Errorf("Status(%d) = %q, want %q", s, got, want)
		}
	}
}
