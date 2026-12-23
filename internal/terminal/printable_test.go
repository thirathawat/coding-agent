package terminal

import (
	"strings"
	"testing"
)

func TestPrintable(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"text", "สวัสดี, naïve 👩‍💻 ❤️\n\tcode", "สวัสดี, naïve 👩‍💻 ❤️\n\tcode"},
		{"escape sequence", "a\x1b[2Kb", `a\x1b[2Kb`},
		{"overwritten line", "rm -rf ~\rls", `rm -rf ~\rls`},
		{"C1 control character", "a\u009bb", `a\u009bb`},
		{"reversed text", "a\u202eb", `a\u202eb`},
		{"invisible character", "a\u200bb", `a\u200bb`},
		{"line separator", "a\u2028b", `a\u2028b`},
		{"invisible letter", "a\u3164b", `a\u3164b`},
		{"variation selector", "a\ufe00b\U000e0100", `a\ufe00b\U000e0100`},
		{"invalid UTF-8", "a\xffb", `a\xffb`},
		{"replacement character", "a\ufffdb", "a\ufffdb"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Printable(test.text); got != test.want {
				t.Errorf("Printable(%q) = %q, want %q", test.text, got, test.want)
			}
		})
	}
}

func TestPrintableLine(t *testing.T) {
	if got, want := PrintableLine("go test\n\t\x1b"), `go test\n\t\x1b`; got != want {
		t.Errorf("PrintableLine() = %q, want %q", got, want)
	}
}

func TestWriter(t *testing.T) {
	var output strings.Builder
	n, err := Writer{&output}.Write([]byte("a\x1bb"))
	if got, want := output.String(), `a\x1bb`; err != nil || n != 3 || got != want {
		t.Errorf("Write() = %d, %v and wrote %q, want 3 and %q", n, err, got, want)
	}
}
