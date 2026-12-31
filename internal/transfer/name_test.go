package transfer

import (
	"strings"
	"testing"
)

func TestIsSafeName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		// accepted
		{"plain", "a.txt", true},
		{"no extension", "README", true},
		{"unicode", "bài-hát 🎵.mp3", true},
		{"leading space", " a.txt", true},
		{"leading dot", ".gitignore", true},
		{"multiple dots", "a.tar.gz", true},
		{"reserved as prefix only", "console.txt", true},
		{"reserved plus digit 0", "COM0", true},
		{"reserved plus digit 10", "COM10", true},
		{"exactly max length", strings.Repeat("a", maxNameLen), true},
		{"max length in multibyte", strings.Repeat("é", maxNameLen/2), true},

		// path structure
		{"empty", "", false},
		{"dot", ".", false},
		{"dotdot", "..", false},
		{"parent", "../x", false},
		{"absolute", "/etc/passwd", false},
		{"slash", "a/b", false},
		{"backslash", `a\b`, false},
		{"invalid utf8", "a\xffb", false},

		// length
		{"one over max", strings.Repeat("a", maxNameLen+1), false},
		{"multibyte over max in bytes", strings.Repeat("é", maxNameLen/2+1), false},

		// characters Windows forbids
		{"less than", "a<b", false},
		{"greater than", "a>b", false},
		{"colon", "a:b", false},
		{"double quote", `a"b`, false},
		{"pipe", "a|b", false},
		{"question mark", "a?b", false},
		{"asterisk", "a*b", false},
		{"newline", "a\nb", false},
		{"nul byte", "a\x00b", false},
		{"tab", "a\tb", false},
		{"unit separator", "a\x1fb", false},
		{"delete", "a\x7fb", false},

		// trailing dot or space
		{"trailing dot", "foo.", false},
		{"trailing space", "foo ", false},
		{"trailing dot after extension", "foo.txt.", false},

		// reserved device names
		{"CON", "CON", false},
		{"lowercase con", "con", false},
		{"mixed case Nul", "Nul", false},
		{"PRN", "PRN", false},
		{"AUX", "AUX", false},
		{"COM1", "COM1", false},
		{"COM9", "com9", false},
		{"LPT1", "LPT1", false},
		{"LPT9", "lpt9", false},
		{"with extension", "con.txt", false},
		{"with double extension", "Nul.tar.gz", false},
		{"with trailing space before dot", "con .txt", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSafeName(tt.in); got != tt.want {
				t.Errorf("isSafeName(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
