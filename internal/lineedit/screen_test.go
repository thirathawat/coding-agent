package lineedit

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// screen imitates the parts of a terminal that the editor uses, to show what the user would see.
type screen struct {
	width       int
	rows        [][]string
	row, column int
}

func (s *screen) Write(output []byte) (int, error) {
	text := []rune(string(output))
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\r':
			s.column = 0
		case '\n':
			s.row++
		case 0x1b:
			end := i + 2
			for unicode.IsDigit(text[end]) || text[end] == ';' {
				end++
			}
			if err := s.control(string(text[i+2:end]), text[end]); err != nil {
				return 0, err
			}
			i = end
		default:
			s.put(c)
		}
	}
	return len(output), nil
}

func (s *screen) control(parameter string, final rune) error {
	count, err := strconv.Atoi(parameter)
	if err != nil {
		count = 1
	}
	switch final {
	case 'A':
		s.row = max(0, s.row-count)
	case 'C':
		s.column = min(s.width-1, s.column+count)
	case 'H':
		s.row, s.column = 0, 0
	case 'J':
		if parameter == "2" {
			s.rows = nil
			return nil
		}
		s.cell()
		clear(s.rows[s.row][min(s.column, s.width-1):])
		s.rows = s.rows[:s.row+1]
	case 'm':
	default:
		return fmt.Errorf("unexpected control sequence %q%c", parameter, final)
	}
	return nil
}

// cell makes sure that the current row exists.
func (s *screen) cell() {
	for len(s.rows) <= s.row {
		s.rows = append(s.rows, make([]string, s.width))
	}
}

func (s *screen) put(c rune) {
	width := 1
	if unicode.Is(unicode.Mn, c) {
		width = 0
	} else if unicode.Is(unicode.Han, c) {
		width = 2
	}
	// Like a real terminal, wait for the next character before moving to the next row.
	if s.column+width > s.width {
		s.row++
		s.column = 0
	}
	s.cell()
	if width == 0 {
		s.rows[s.row][s.column-1] += string(c)
		return
	}
	s.rows[s.row][s.column] = string(c)
	s.column += width
}

// String returns the rows with a bar at the cursor.
func (s *screen) String() string {
	var lines []string
	for i := range max(len(s.rows), s.row+1) {
		var line strings.Builder
		for column := range s.width + 1 {
			if i == s.row && column == s.column {
				line.WriteString("|")
			}
			if i < len(s.rows) && column < s.width {
				cell := s.rows[i][column]
				if cell == "" && column < s.column && i == s.row && (column == 0 || !unicode.Is(unicode.Han, []rune(s.rows[i][column-1] + " ")[0])) {
					cell = " "
				}
				line.WriteString(cell)
			}
		}
		lines = append(lines, strings.TrimRight(line.String(), " "))
	}
	return strings.Join(lines, "\n")
}
