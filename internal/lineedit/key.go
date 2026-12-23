package lineedit

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"
)

// keyCode says what a key does.
type keyCode int

const (
	keyUnknown keyCode = iota
	keyText
	keyEnter
	keyInterrupt
	// keyEOF ends the input if the line is empty, and otherwise deletes a character.
	keyEOF
	keyBackspace
	keyDelete
	keyDeleteToStart
	keyDeleteToEnd
	keyDeleteWord
	keyClear
	keyUp
	keyDown
	keyRight
	keyLeft
	keyHome
	keyEnd
)

// key is a key that the user pressed, or a text that the user pasted. Only keyText has text.
type key struct {
	code keyCode
	text string
}

// controlKeys maps the bytes that terminals send for control characters.
var controlKeys = map[byte]keyCode{
	'\r': keyEnter,
	'\n': keyEnter,
	0x7f: keyBackspace,

	control('A'): keyHome,
	control('B'): keyLeft,
	control('C'): keyInterrupt,
	control('D'): keyEOF,
	control('E'): keyEnd,
	control('F'): keyRight,
	control('H'): keyBackspace,
	control('K'): keyDeleteToEnd,
	control('L'): keyClear,
	control('N'): keyDown,
	control('P'): keyUp,
	control('U'): keyDeleteToStart,
	control('W'): keyDeleteWord,
}

// sequenceKeys maps the last byte of an escape sequence.
var sequenceKeys = map[byte]keyCode{
	'A': keyUp,
	'B': keyDown,
	'C': keyRight,
	'D': keyLeft,
	'F': keyEnd,
	'H': keyHome,
}

// numberedKeys maps the number in an escape sequence that ends with ~.
var numberedKeys = map[string]keyCode{
	"1": keyHome,
	"3": keyDelete,
	"4": keyEnd,
	"7": keyHome,
	"8": keyEnd,
}

const (
	escape = 0x1b
	// pasteStart is the number in the escape sequence before a pasted text.
	pasteStart = "200"
	pasteEnd   = "\x1b[201~"
)

// control returns the byte that a terminal sends for a letter with the Control key.
func control(letter byte) byte {
	return letter & 0x1f
}

func readKey(input io.Reader) (key, error) {
	first, err := readByte(input)
	if err != nil {
		return key{}, err
	}
	return readKeyAfter(first, input)
}

// readKeyAfter reads the rest of the key that starts with first.
func readKeyAfter(first byte, input io.Reader) (key, error) {
	if first == escape {
		return readSequence(input)
	}
	if first == '\t' {
		return key{code: keyText, text: "\t"}, nil
	}
	if first < ' ' || first == 0x7f {
		return key{code: controlKeys[first]}, nil
	}
	text := []byte{first}
	for !utf8.FullRune(text) {
		next, err := readByte(input)
		if err != nil {
			return key{}, err
		}
		text = append(text, next)
	}
	return key{code: keyText, text: string(text)}, nil
}

// readSequence reads the rest of a key that sends an escape character, such as ESC [ 3 ~ or ESC O H. The
// character can also come from the Escape key, and then another key follows.
func readSequence(input io.Reader) (key, error) {
	kind, err := readByte(input)
	if err != nil {
		return key{}, err
	}
	if kind != '[' && kind != 'O' {
		next, err := readKeyAfter(kind, input)
		if kind != escape && next.code == keyText {
			// A character after an escape character is a shortcut that the editor doesn't have.
			return key{}, err
		}
		return next, err
	}
	var parameters []byte
	for {
		next, err := readByte(input)
		switch {
		case err != nil:
			return key{}, err
		case next < ' ' || next >= 0x7f:
			return readKeyAfter(next, input)
		case next == '~' && string(parameters) == pasteStart:
			return readPaste(input)
		case next == '~':
			return key{code: numberedKeys[string(parameters)]}, nil
		case next >= '@':
			return key{code: sequenceKeys[next]}, nil
		}
		parameters = append(parameters, next)
	}
}

// readPaste reads a pasted text, in which no character works as a key.
func readPaste(input io.Reader) (key, error) {
	var text []byte
	for !bytes.HasSuffix(text, []byte(pasteEnd)) {
		next, err := readByte(input)
		if err != nil {
			return key{}, err
		}
		text = append(text, next)
	}
	// Terminals send the Enter key for the line ends.
	lines := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimSuffix(string(text), pasteEnd))
	return key{code: keyText, text: lines}, nil
}

func readByte(input io.Reader) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(input, b[:])
	return b[0], err
}
