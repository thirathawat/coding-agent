package lineedit

import (
	"errors"
	"io"
	"strings"
	"testing"
)

const (
	up, down, right, left = "\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D"
	home, end, deleteKey  = "\x1b[H", "\x1b[F", "\x1b[3~"
	backspace             = "\x7f"
)

// readLine sends keys to an editor and returns the result with what the screen shows at the end.
func readLine(t *testing.T, keys string, editor Editor) (string, *screen, error) {
	t.Helper()
	screen := &screen{width: 20}
	editor.Input = strings.NewReader(keys)
	editor.Output = screen
	editor.Size = func() (int, int) { return screen.width, 3 }
	line, err := editor.ReadLine("$ ")
	return line, screen, err
}

func TestReadLineEdits(t *testing.T) {
	tests := map[string]struct{ keys, want string }{
		"typing":                       {"echo hi", "echo hi"},
		"insert before cursor":         {"helo" + left + "l", "hello"},
		"insert after moving right":    {"ac" + left + left + right + "b", "abc"},
		"movement stops at the ends":   {left + "a" + right + right + "b", "ab"},
		"home and end":                 {"b" + home + "a" + end + "c", "abc"},
		"other home and end sequences": {"b\x1b[1~a\x1b[4~c\x1bOHx\x1bOFy", "xabcy"},
		"control A, E, B, and F":       {"b\x01a\x05d\x02c\x06e", "abcde"},
		"backspace":                    {"abc" + left + backspace, "ac"},
		"control H":                    {"ab\x08", "a"},
		"backspace at the start":       {"a" + home + backspace, "a"},
		"delete":                       {"abc" + home + deleteKey, "bc"},
		"delete at the end":            {"a" + deleteKey, "a"},
		"control D deletes":            {"ab" + home + "\x04", "b"},
		"control K":                    {"abc" + left + "\x0b", "ab"},
		"control U":                    {"abc" + left + "\x15", "c"},
		"control W":                    {"echo one  two  \x17", "echo one  "},
		"control W in a word":          {"echo two" + left + "\x17", "echo o"},
		"modified arrow":               {"ab\x1b[1;5Dc", "acb"},
		"unknown keys":                 {"a\x1b[15~\x1b[Zb\x00\x1bx", "ab"},
		"Thai vowels and tone marks":   {"กี่ข" + left + backspace, "ข"},
		"Thai movement":                {"กี่" + left + "ข", "ขกี่"},
		"Thai deletion":                {"กี่ข" + home + deleteKey, "ข"},
		"paste":                        {"a" + left + "\x1b[200~b\r\nc\rd\n\x03\x1b[A\x1b[201~e", "b\nc\nd\n\x03\x1b[Aea"},
		"escape before a paste":        {"\x1b\x1b[200~a\rb\x1b[201~c", "a\nbc"},
		"escape before control A":      {"b\x1b\x01a", "ab"},
		"escape before Thai":           {"a\x1bกb", "ab"},
		"unfinished sequence, paste":   {"\x1b[\x1b[200~a\rb\x1b[201~c", "a\nbc"},
		"unfinished sequence, control": {"b\x1b[\x01a", "ab"},
		"unfinished sequence, delete":  {"ab\x1b[" + backspace, "a"},
		"unfinished sequence, Thai":    {"a\x1b[กb", "aกb"},
		"empty paste":                  {"a\x1b[200~\x1b[201~b", "ab"},
		"tab":                          {"a\tb", "a\tb"},
		"invalid UTF-8":                {"a\xffb" + left + left + backspace, "\xffb"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _, err := readLine(t, tt.keys+"\r", Editor{})
			if err != nil || got != tt.want {
				t.Errorf("ReadLine with keys %q = %q, error %v, want %q", tt.keys, got, err, tt.want)
			}
		})
	}
}

func TestReadLineShowsText(t *testing.T) {
	tests := map[string]struct{ keys, want string }{
		"typing":                 {"echo", "$ echo|"},
		"cursor in the line":     {"echo" + left + left, "$ ec|ho"},
		"deleted text":           {"echo" + left + backspace, "$ ec|o"},
		"Thai":                   {"กี่ข" + left, "$ กี่|ข"},
		"wide characters":        {"漢字" + left, "$ 漢|字"},
		"full row":               {strings.Repeat("a", 18), "$ " + strings.Repeat("a", 18) + "\n|"},
		"second row":             {strings.Repeat("a", 19), "$ " + strings.Repeat("a", 18) + "\na|"},
		"back to the first row":  {strings.Repeat("a", 20) + home, "$ |" + strings.Repeat("a", 18) + "\naa"},
		"row removed":            {strings.Repeat("a", 19) + backspace + backspace, "$ " + strings.Repeat("a", 17) + "|"},
		"wide at the end of row": {strings.Repeat("a", 17) + "漢", "$ " + strings.Repeat("a", 17) + "\n漢|"},
		"hidden characters":      {"\x1b[200~a\u202eb\U000e0041\nc\x1b[201~", `$ a\u202eb\U000e0041` + "\n" + `\nc|`},
		"more rows than fit":     {strings.Repeat("a", 18) + strings.Repeat("b", 20) + strings.Repeat("c", 20) + "d", strings.Repeat("b", 20) + "\n" + strings.Repeat("c", 20) + "\nd|"},
		"first rows of many":     {strings.Repeat("a", 18) + strings.Repeat("b", 20) + strings.Repeat("c", 20) + "d" + home, "$ |" + strings.Repeat("a", 18) + "\n" + strings.Repeat("b", 20) + "\n" + strings.Repeat("c", 20)},
		"cleared screen":         {"ab" + left + "\x0c", "$ a|b"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, screen, err := readLine(t, tt.keys, Editor{})
			if !errors.Is(err, io.EOF) {
				t.Fatalf("ReadLine error = %v, want %v", err, io.EOF)
			}
			if got := screen.String(); got != tt.want {
				t.Errorf("after keys %q the screen shows\n%s\nwant\n%s", tt.keys, got, tt.want)
			}
		})
	}
}

func TestReadLineKeepsUnfinishedRow(t *testing.T) {
	tests := map[string]struct{ output, want string }{
		"empty row":     {"hello\r\n", "hello\n$ |"},
		"part of a row": {"hello", "hello%\n$ |"},
		"last column":   {strings.Repeat("a", 19), strings.Repeat("a", 19) + "%\n$ |"},
		"full row":      {strings.Repeat("a", 20), strings.Repeat("a", 20) + "\n$ |"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			screen := &screen{width: 20}
			if _, err := screen.Write([]byte(tt.output)); err != nil {
				t.Fatal(err)
			}
			editor := Editor{Input: strings.NewReader(""), Output: screen, Size: func() (int, int) { return screen.width, 24 }}
			if _, err := editor.ReadLine("$ "); !errors.Is(err, io.EOF) {
				t.Fatalf("ReadLine error = %v, want %v", err, io.EOF)
			}
			if got := screen.String(); got != tt.want {
				t.Errorf("after output %q the screen shows\n%s\nwant\n%s", tt.output, got, tt.want)
			}
		})
	}
}

func TestReadLineEnds(t *testing.T) {
	tests := map[string]struct {
		keys, line string
		err        error
		screen     string
	}{
		"enter":                      {"ab" + left + "\r", "ab", nil, "$ ab\n|"},
		"enter after a full row":     {strings.Repeat("a", 18) + "\r", strings.Repeat("a", 18), nil, "$ " + strings.Repeat("a", 18) + "\n\n|"},
		"control C":                  {"ab" + left + "\x03", "", ErrInterrupted, "$ ab^C\n|"},
		"control D on an empty line": {"\x04", "", io.EOF, "$\n|"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			line, screen, err := readLine(t, tt.keys, Editor{})
			if line != tt.line || !errors.Is(err, tt.err) || screen.String() != tt.screen {
				t.Errorf("ReadLine with keys %q = %q, error %v, screen\n%s\nwant %q, error %v, screen\n%s",
					tt.keys, line, err, screen, tt.line, tt.err, tt.screen)
			}
		})
	}
}

func TestReadLineReadsNothingAfterEnter(t *testing.T) {
	input := strings.NewReader("a\rrest")
	editor := Editor{Input: input, Output: io.Discard, Size: func() (int, int) { return 80, 24 }}
	if _, err := editor.ReadLine("$ "); err != nil {
		t.Fatal(err)
	}
	if rest, err := io.ReadAll(input); err != nil || string(rest) != "rest" {
		t.Errorf("input after ReadLine = %q, error %v, want %q", rest, err, "rest")
	}
}

func TestReadLineEndsInPaste(t *testing.T) {
	if line, _, err := readLine(t, "a\x1b[200~b\r", Editor{}); !errors.Is(err, io.EOF) {
		t.Errorf("ReadLine = %q, %v, want %v", line, err, io.EOF)
	}
}

func TestReadLineRecallsHistory(t *testing.T) {
	history := []string{"first", "second\tline"}
	tests := map[string]struct{ keys, line, screen string }{
		"last":                  {up, "second\tline", "$ second\\tline|"},
		"first":                 {up + up, "first", "$ first|"},
		"stops at the first":    {up + up + up, "first", "$ first|"},
		"back to the new line":  {"new" + up + up + down + down, "new", "$ new|"},
		"stops at the new line": {"new" + down, "new", "$ new|"},
		"edited":                {up + up + "ly", "firstly", "$ firstly|"},
		"control P and N":       {"\x10\x10\x0e", "second\tline", "$ second\\tline|"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, screen, err := readLine(t, tt.keys, Editor{History: history})
			if !errors.Is(err, io.EOF) {
				t.Fatalf("ReadLine error = %v, want %v", err, io.EOF)
			}
			line, _, err := readLine(t, tt.keys+"\r", Editor{History: history})
			if err != nil || line != tt.line || screen.String() != tt.screen {
				t.Errorf("ReadLine with keys %q = %q, error %v, screen %s, want %q, screen %s", tt.keys, line, err, screen, tt.line, tt.screen)
			}
		})
	}
}
