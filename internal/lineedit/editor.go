// Package lineedit reads lines that the user can edit in a terminal.
package lineedit

import (
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrInterrupted reports that the user pressed Control+C.
var ErrInterrupted = errors.New("interrupted")

// Editor reads lines from a terminal in raw mode, in which the terminal passes on every key and shows
// only what the editor writes. The terminal should mark pasted text, with the mode that ESC [ ? 2004 h
// starts.
type Editor struct {
	Input  io.Reader
	Output io.Writer
	// Size returns the number of columns and rows of the terminal.
	Size func() (width, height int)
	// History holds the lines that the user can recall, with the oldest first.
	History []string
}

// ReadLine shows a prompt and returns the line that the user enters. It returns io.EOF if the user
// presses Control+D on an empty line, and ErrInterrupted for Control+C. Only pasted text can add line ends
// to the line. ReadLine doesn't read any input after the line.
func (e *Editor) ReadLine(prompt string) (string, error) {
	s := session{editor: e, prompt: prompt, historyIndex: len(e.History)}
	s.startRow()
	s.draw()
	for s.err == nil {
		key, err := readKey(e.Input)
		if err != nil {
			return "", err
		}
		if key.code == keyEnter {
			s.leave("\r\n")
			return s.line, s.err
		}
		s.handle(key)
	}
	return "", s.err
}

// session is the state while the user edits one line.
type session struct {
	editor *Editor
	prompt string
	line   string
	// cursor is the index in line of the character that the cursor is on.
	cursor int
	// cursorRow is the row of the cursor on the screen, counted from the start of the prompt.
	cursorRow int
	// historyIndex is the index in the history of the line, or the length of the history for a new one.
	historyIndex int
	// newLine keeps the new line while the user looks at the history.
	newLine string
	// err ends the session. It is the first failed write, or why the line has no result.
	err error
}

func (s *session) handle(key key) {
	switch key.code {
	case keyText:
		s.insert(key.text)
	case keyInterrupt:
		s.leave("^C\r\n")
		s.end(ErrInterrupted)
	case keyEOF:
		if s.line == "" {
			s.leave("\r\n")
			s.end(io.EOF)
			return
		}
		s.remove(s.cursor, s.nextCharacter())
	case keyDelete:
		s.remove(s.cursor, s.nextCharacter())
	case keyBackspace:
		s.remove(s.previousCharacter(), s.cursor)
	case keyDeleteToStart:
		s.remove(0, s.cursor)
	case keyDeleteToEnd:
		s.remove(s.cursor, len(s.line))
	case keyDeleteWord:
		s.remove(s.previousWord(), s.cursor)
	case keyLeft:
		s.moveTo(s.previousCharacter())
	case keyRight:
		s.moveTo(s.nextCharacter())
	case keyHome:
		s.moveTo(0)
	case keyEnd:
		s.moveTo(len(s.line))
	case keyUp:
		s.recall(s.historyIndex - 1)
	case keyDown:
		s.recall(s.historyIndex + 1)
	case keyClear:
		s.write("\x1b[H\x1b[2J")
		s.cursorRow = 0
		s.draw()
	}
}

func (s *session) insert(text string) {
	s.line = s.line[:s.cursor] + text + s.line[s.cursor:]
	s.moveTo(s.cursor + len(text))
}

// remove deletes the text between two indexes and leaves the cursor there.
func (s *session) remove(start, end int) {
	s.line = s.line[:start] + s.line[end:]
	s.moveTo(start)
}

func (s *session) moveTo(cursor int) {
	s.cursor = cursor
	s.draw()
}

// nextCharacter returns the index after the character at the cursor. Marks, such as the Thai vowels above
// a consonant, belong to the character before them.
func (s *session) nextCharacter() int {
	_, size := utf8.DecodeRuneInString(s.line[s.cursor:])
	next := s.cursor + size
	for next < len(s.line) {
		mark, size := utf8.DecodeRuneInString(s.line[next:])
		if !isMark(mark) {
			break
		}
		next += size
	}
	return next
}

func (s *session) previousCharacter() int {
	previous := s.cursor
	for previous > 0 {
		char, size := utf8.DecodeLastRuneInString(s.line[:previous])
		previous -= size
		if !isMark(char) {
			break
		}
	}
	return previous
}

// previousWord returns the index of the start of the word before the cursor.
func (s *session) previousWord() int {
	text := strings.TrimRightFunc(s.line[:s.cursor], unicode.IsSpace)
	return strings.LastIndexFunc(text, unicode.IsSpace) + 1
}

// recall replaces the line with one from the history, or with the new line after the last one.
func (s *session) recall(index int) {
	history := s.editor.History
	if index < 0 || index > len(history) {
		return
	}
	if s.historyIndex == len(history) {
		s.newLine = s.line
	}
	s.historyIndex = index
	s.line = s.newLine
	if index < len(history) {
		s.line = history[index]
	}
	s.moveTo(len(s.line))
}

// end records why the session ends, unless a write failed before.
func (s *session) end(reason error) {
	if s.err == nil {
		s.err = reason
	}
}

func (s *session) write(text string) {
	if s.err == nil {
		_, s.err = io.WriteString(s.editor.Output, text)
	}
}
