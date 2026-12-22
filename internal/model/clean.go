package model

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clean makes untrusted text (device strings, log lines, sysfs content) safe to
// print: control and formatting characters are removed, whitespace controls
// become spaces and invalid UTF-8 is replaced.
func Clean(s string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
