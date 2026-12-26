package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/thirathawat/coding-agent/internal/agent"
)

const (
	maxFoundFiles   = 500
	maxFoundLines   = 200
	maxFoundLineLen = 300
	leftOutFiles    = "Files that Git ignores and nested Git repositories are left out."
	moreResults     = "[There are more. Use a narrower pattern.]"
)

// FindFiles returns the tool that lists files by path.
func FindFiles(project Project) agent.Tool {
	return agent.Tool{
		Name:        "find_files",
		Description: "List the files of the project whose path matches a pattern. " + leftOutFiles,
		Parameters: []agent.Parameter{{
			Name:        "pattern",
			Type:        agent.String,
			IsRequired:  true,
			Description: `Regular expression in RE2 syntax, such as "_test\.go$" or "^docs/". It can match a part of the path, which is relative to the project`,
		}},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			var arguments struct {
				Pattern string `json:"pattern"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			pattern, err := regexp.Compile(arguments.Pattern)
			if err != nil {
				return agent.Action{}, err
			}
			return agent.Action{
				Summary: "Find files that match " + arguments.Pattern,
				Run:     func(ctx context.Context) (string, error) { return project.findFiles(ctx, pattern) },
			}, nil
		},
	}
}

// SearchText returns the tool that finds lines in files.
func SearchText(project Project) agent.Tool {
	return agent.Tool{
		Name: "search_text",
		Description: "Find the lines in the project's text files that match a pattern. " +
			"The result has the path and the number of each line. " + leftOutFiles,
		Parameters: []agent.Parameter{
			{
				Name:        "pattern",
				Type:        agent.String,
				IsRequired:  true,
				Description: `Regular expression in RE2 syntax for a part of the line. Start it with (?i) to ignore case`,
			},
			{
				Name:        "files",
				Type:        agent.String,
				Description: `Regular expression for the paths to search, such as "\.go$". The default is all files`,
			},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			var arguments struct {
				Pattern string `json:"pattern"`
				Files   string `json:"files"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			pattern, err := regexp.Compile(arguments.Pattern)
			if err != nil {
				return agent.Action{}, err
			}
			files, err := regexp.Compile(arguments.Files)
			if err != nil {
				return agent.Action{}, err
			}
			summary := "Search for " + arguments.Pattern
			if arguments.Files != "" {
				summary += " in files that match " + arguments.Files
			}
			return agent.Action{
				Summary: summary,
				Run:     func(ctx context.Context) (string, error) { return project.searchText(ctx, pattern, files) },
			}, nil
		},
	}
}

func (p Project) findFiles(ctx context.Context, pattern *regexp.Regexp) (string, error) {
	names, err := p.listFiles(ctx)
	if err != nil {
		return "", err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !pattern.MatchString(name) })
	if len(names) == 0 {
		return "No files match.", nil
	}
	if len(names) > maxFoundFiles {
		return strings.Join(names[:maxFoundFiles], "\n") + "\n" + moreResults, nil
	}
	return strings.Join(names, "\n") + "\n", nil
}

func (p Project) searchText(ctx context.Context, pattern, files *regexp.Regexp) (string, error) {
	names, err := p.listFiles(ctx)
	if err != nil {
		return "", err
	}

	var matches []string
	unreadable := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(matches) > maxFoundLines {
			break
		}
		if !files.MatchString(name) {
			continue
		}
		text, err := readText(file{path: filepath.Join(p.root, name), name: name})
		if err != nil {
			unreadable++
			continue
		}
		matches = append(matches, matchingLines(name, text, pattern, maxFoundLines+1-len(matches))...)
	}

	var result strings.Builder
	for _, match := range matches[:min(len(matches), maxFoundLines)] {
		result.WriteString(match + "\n")
	}
	if len(matches) == 0 {
		result.WriteString("No lines match.\n")
	}
	if len(matches) > maxFoundLines {
		result.WriteString(moreResults + "\n")
	}
	if unreadable > 0 {
		fmt.Fprintf(&result, "[Files that couldn't be read as text: %d]", unreadable)
	}
	return result.String(), nil
}

// matchingLines returns up to limit lines of a file that match a pattern, each after the file's name and its number.
func matchingLines(name, text string, pattern *regexp.Regexp, limit int) []string {
	var matches []string
	number := 0
	for line := range strings.Lines(text) {
		if len(matches) == limit {
			break
		}
		number++
		line = strings.TrimRight(line, "\r\n")
		if pattern.MatchString(line) {
			matches = append(matches, fmt.Sprintf("%s:%d: %s", name, number, shorten(line)))
		}
	}
	return matches
}

func shorten(line string) string {
	characters := []rune(line)
	if len(characters) <= maxFoundLineLen {
		return line
	}
	return string(characters[:maxFoundLineLen]) + "..."
}
