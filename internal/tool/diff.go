package tool

import (
	"fmt"
	"strings"
)

// diffContext is how many unchanged lines a diff shows on each side.
const diffContext = 3

// diff shows the lines that differ between two texts, from the first difference to the last.
func diff(before, after string) string {
	if before == after {
		return ""
	}
	oldLines, newLines := splitLines(before), splitLines(after)
	start := 0
	for start < min(len(oldLines), len(newLines)) && oldLines[start] == newLines[start] {
		start++
	}
	oldEnd, newEnd := len(oldLines), len(newLines)
	for oldEnd > start && newEnd > start && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	var result strings.Builder
	write := func(mark string, lines []string) {
		for _, line := range lines {
			result.WriteString(mark + line)
			if !strings.HasSuffix(line, "\n") {
				result.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	firstLine := max(0, start-diffContext)
	fmt.Fprintf(&result, "@@ line %d @@\n", firstLine+1)
	write(" ", oldLines[firstLine:start])
	write("-", oldLines[start:oldEnd])
	write("+", newLines[start:newEnd])
	write(" ", oldLines[oldEnd:min(len(oldLines), oldEnd+diffContext)])
	return result.String()
}

// splitLines returns the lines of text with their line ends.
func splitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	return lines
}
