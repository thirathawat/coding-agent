// Package printable makes text safe to show in a terminal.
package printable

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text returns text with escapes instead of the characters that control the terminal or that can't be
// seen. Otherwise, a file or a command could change what the user sees.
func Text(text string) string {
	var result strings.Builder
	for len(text) > 0 {
		char, size := utf8.DecodeRuneInString(text)
		if isPrintable(char, size) {
			result.WriteString(text[:size])
		} else {
			quoted := fmt.Sprintf("%+q", text[:size])
			result.WriteString(quoted[1 : len(quoted)-1])
		}
		text = text[size:]
	}
	return result.String()
}

// Line returns text like Text, but in one line.
func Line(text string) string {
	return strings.NewReplacer("\n", `\n`, "\t", `\t`).Replace(Text(text))
}

func isPrintable(char rune, size int) bool {
	switch char {
	case '\n', '\t':
		return true
	case '\u200c', '\u200d', '\ufe0e', '\ufe0f':
		// Several scripts and emoji need the joiners, and emoji need these variation selectors.
		return true
	case utf8.RuneError:
		return size > 1
	}
	return !unicode.In(char, unicode.C, unicode.Zl, unicode.Zp,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// Writer writes text to Output like Text returns it. Each call has to write complete characters.
type Writer struct{ Output io.Writer }

// Write writes the printable form of text, and returns the length of text itself.
func (w Writer) Write(text []byte) (int, error) {
	if _, err := io.WriteString(w.Output, Text(string(text))); err != nil {
		return 0, err
	}
	return len(text), nil
}
