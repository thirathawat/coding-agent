package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/thirathawat/coding-agent/internal/agent"
)

// The limits of one result, which keep a large file from filling up the conversation.
const (
	maxReadLines = 2000
	maxReadBytes = 100_000
)

// ReadFile returns the tool that reads text files.
func ReadFile(project Project) agent.Tool {
	return agent.Tool{
		Name: "read_file",
		Description: "Read a text file. Each line starts with its number and a tab, which aren't part of the file. " +
			"A long file is cut off, with a note that says where to continue.",
		Parameters: []agent.Parameter{
			{Name: "path", Type: agent.String, Description: "Path of the file", IsRequired: true},
			{
				Name:        "first_line",
				Type:        agent.Integer,
				Description: "Number of the first line to read. The default is 1",
			},
			{
				Name:        "line_count",
				Type:        agent.Integer,
				Description: fmt.Sprintf("How many lines to read. The default and the maximum are %d", maxReadLines),
			},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			arguments := struct {
				Path      string `json:"path"`
				FirstLine int    `json:"first_line"`
				LineCount int    `json:"line_count"`
			}{FirstLine: 1, LineCount: maxReadLines}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			if arguments.FirstLine < 1 {
				return agent.Action{}, errors.New("first_line must be at least 1")
			}
			if arguments.LineCount < 1 {
				return agent.Action{}, errors.New("line_count must be at least 1")
			}

			file, err := project.locate(arguments.Path)
			if err != nil {
				return agent.Action{}, err
			}
			var permission *agent.Permission
			if file.isOutside {
				permission = &agent.Permission{Scope: "read files in " + filepath.Dir(file.path)}
			}
			return agent.Action{
				Summary:    "Read " + file.name,
				Permission: permission,
				Run: func(context.Context) (string, error) {
					text, err := readText(file)
					if err != nil {
						return "", err
					}
					return numberLines(text, arguments.FirstLine, min(arguments.LineCount, maxReadLines))
				},
			}, nil
		},
	}
}

// numberLines returns up to count lines of text from the line with the number first, each after its number.
func numberLines(text string, first, count int) (string, error) {
	if text == "" {
		return "The file is empty.", nil
	}
	lines := strings.SplitAfter(strings.TrimSuffix(text, "\n"), "\n")
	if first > len(lines) {
		return "", fmt.Errorf("the file has only %d lines", len(lines))
	}

	var result strings.Builder
	next := first
	for ; next <= len(lines) && next < first+count; next++ {
		line := strings.TrimSuffix(lines[next-1], "\n")
		if result.Len()+len(line) > maxReadBytes {
			break
		}
		fmt.Fprintf(&result, "%d\t%s\n", next, line)
	}
	if next == first {
		return "", fmt.Errorf("line %d is too long, with %d bytes", first, len(lines[first-1]))
	}
	if next <= len(lines) {
		fmt.Fprintf(&result, "[The file has %d lines. Continue at line %d.]", len(lines), next)
	}
	return result.String(), nil
}
