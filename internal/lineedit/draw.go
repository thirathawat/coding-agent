package lineedit

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/thirathawat/coding-agent/internal/printable"
)

// startRow moves to an empty row, and marks output before it that has no line end. The editor can't ask
// for the column of the cursor, so it writes one full row: after a row with output, that ends on the next
// row, and otherwise on the same one, where the prompt replaces it.
func (s *session) startRow() {
	width, _ := s.editor.Size()
	s.write("\x1b[7m%\x1b[m" + strings.Repeat(" ", width-1) + "\r")
}

// draw replaces the prompt and the line on the screen, and puts the cursor in its place. If the screen has
// too few rows, it shows those up to the cursor.
func (s *session) draw() {
	width, height := s.editor.Size()
	rows, _ := wrap(printable.Line(s.prompt+s.line), width)
	toCursor, column := wrap(printable.Line(s.prompt+s.line[:s.cursor]), width)
	first := max(0, len(toCursor)-height)
	rows = rows[first:min(first+height, len(rows))]
	cursorRow := len(toCursor) - 1 - first

	var output strings.Builder
	if s.cursorRow > 0 {
		fmt.Fprintf(&output, "\x1b[%dA", s.cursorRow)
	}
	output.WriteString("\r\x1b[J" + strings.Join(rows, ""))
	if len(rows) > 1 && rows[len(rows)-1] == "" {
		// The terminal stays on a full row until the next character.
		output.WriteString("\r\n")
	}
	if below := len(rows) - 1 - cursorRow; below > 0 {
		fmt.Fprintf(&output, "\x1b[%dA", below)
	}
	output.WriteString("\r")
	if column > 0 {
		fmt.Fprintf(&output, "\x1b[%dC", column)
	}
	s.write(output.String())
	s.cursorRow = cursorRow
}

// leave writes text after the line and starts a new drawing area below it. The text ends with a new row.
func (s *session) leave(text string) {
	s.moveTo(len(s.line))
	s.write(text)
	s.cursorRow = 0
}

// wrap returns the rows that text takes on a screen with the given number of columns, and the column after it.
// The last row is empty if the text ends with a full one.
func wrap(text string, width int) (rows []string, column int) {
	start := 0
	for i, char := range text {
		columns := columnCount(char)
		if column+columns > width {
			rows = append(rows, text[start:i])
			start, column = i, 0
		}
		column += columns
	}
	rows = append(rows, text[start:])
	if column == width {
		return append(rows, ""), 0
	}
	return rows, column
}

// isMark reports whether a character shares the columns of the character before it.
func isMark(char rune) bool {
	return unicode.In(char, unicode.Mn, unicode.Me, unicode.Cf)
}

// wideCharacters take two columns. The table has the common blocks of Unicode's East Asian Width.
var wideCharacters = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1100, Hi: 0x115f, Stride: 1},
		{Lo: 0x2e80, Hi: 0x303e, Stride: 1},
		{Lo: 0x3041, Hi: 0xa4cf, Stride: 1},
		{Lo: 0xac00, Hi: 0xd7a3, Stride: 1},
		{Lo: 0xf900, Hi: 0xfaff, Stride: 1},
		{Lo: 0xfe30, Hi: 0xfe6f, Stride: 1},
		{Lo: 0xff00, Hi: 0xff60, Stride: 1},
		{Lo: 0xffe0, Hi: 0xffe6, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x1f300, Hi: 0x1f64f, Stride: 1},
		{Lo: 0x1f680, Hi: 0x1f6ff, Stride: 1},
		{Lo: 0x1f900, Hi: 0x1faff, Stride: 1},
		{Lo: 0x20000, Hi: 0x3fffd, Stride: 1},
	},
}

func columnCount(char rune) int {
	switch {
	case isMark(char):
		return 0
	case unicode.Is(wideCharacters, char):
		return 2
	default:
		return 1
	}
}
