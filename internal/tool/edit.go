package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/thirathawat/coding-agent/internal/agent"
)

// EditFile returns the tool that replaces a part of a file.
func EditFile(project Project) agent.Tool {
	return agent.Tool{
		Name:        "edit_file",
		Description: "Replace a part of a text file. Read the file first, to know its exact text.",
		Parameters: []agent.Parameter{
			{Name: "path", Type: agent.String, Description: "Path of the file", IsRequired: true},
			{
				Name:        "old_text",
				Type:        agent.String,
				IsRequired:  true,
				Description: "Exact text to replace, without line numbers. It must be in the file only once, so include as much of the text around it as that takes",
			},
			{Name: "new_text", Type: agent.String, Description: "Text to put in its place", IsRequired: true},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			var arguments struct {
				Path    string `json:"path"`
				OldText string `json:"old_text"`
				NewText string `json:"new_text"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			file, err := project.locate(arguments.Path)
			if err != nil {
				return agent.Action{}, err
			}
			return changeAction("Edit", file, func() (change, error) {
				before, err := readText(file)
				if err != nil {
					return change{}, err
				}
				after, err := replaceOnce(before, arguments.OldText, arguments.NewText)
				if err != nil {
					return change{}, fmt.Errorf("edit %s: %w", file.name, err)
				}
				return change{file: file, before: before, after: after}, nil
			})
		},
	}
}

func replaceOnce(text, oldText, newText string) (string, error) {
	if oldText == "" {
		return "", errors.New("old_text is empty")
	}
	first := strings.Index(text, oldText)
	if first < 0 {
		return "", errors.New("the file doesn't have old_text")
	}
	if first != strings.LastIndex(text, oldText) {
		return "", errors.New("the file has old_text more than once. Include more of the text around it")
	}
	return text[:first] + newText + text[first+len(oldText):], nil
}

// WriteFile returns the tool that writes whole files.
func WriteFile(project Project) agent.Tool {
	return agent.Tool{
		Name: "write_file",
		Description: "Create a text file, or replace everything in it. Missing directories are created. " +
			"To change a part of a file, use edit_file.",
		Parameters: []agent.Parameter{
			{Name: "path", Type: agent.String, Description: "Path of the file", IsRequired: true},
			{Name: "content", Type: agent.String, Description: "Complete new content of the file", IsRequired: true},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			var arguments struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			file, err := project.locate(arguments.Path)
			if err != nil {
				return agent.Action{}, err
			}
			return changeAction("Write", file, func() (change, error) {
				before, err := readText(file)
				isNew := errors.Is(err, fs.ErrNotExist)
				if err != nil && !isNew {
					return change{}, err
				}
				return change{file: file, isNew: isNew, before: before, after: arguments.Content}, nil
			})
		},
	}
}

// changeAction returns the action that changes a file, with the change that plan returns.
func changeAction(verb string, file file, plan func() (change, error)) (agent.Action, error) {
	planned, err := plan()
	if err == nil && !planned.isNew && planned.before == planned.after {
		err = fmt.Errorf("this changes nothing in %s", file.name)
	}
	// The error can say what the file has, so Claude only gets it if the user lets Claude have the file.
	if err != nil && !file.isOutside {
		return agent.Action{}, err
	}
	preview := diff(planned.before, planned.after)
	if err != nil {
		preview = "This will fail: " + err.Error()
	}
	return agent.Action{
		Summary:    verb + " " + file.name,
		Permission: &agent.Permission{Scope: changeScope(file), Preview: preview},
		Run: func(context.Context) (string, error) {
			if err != nil {
				return "", err
			}
			if err := planned.apply(); err != nil {
				return "", err
			}
			return "Saved " + file.name, nil
		},
	}, nil
}

// changeScope returns what the user allows together with a change of the file. Files that aren't part of
// the user's work need a permission of their own. That includes the files of Git, because Git runs
// programs that they name.
func changeScope(file file) string {
	if file.isOutside || isGitFile(file.name) {
		return "change " + file.name
	}
	return "change files in the project"
}

func isGitFile(name string) bool {
	for part := range strings.SplitSeq(name, string(filepath.Separator)) {
		// Some file systems ignore case.
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

// change replaces the whole content of a file.
type change struct {
	file          file
	isNew         bool
	before, after string
}

// apply saves the change, unless the file changed since the user saw the change.
func (c change) apply() error {
	current, err := readText(c.file)
	isMissing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !isMissing {
		return err
	}
	if isMissing != c.isNew || current != c.before {
		return fmt.Errorf("%s changed in the meantime. Read it again", c.file.name)
	}
	if err := os.MkdirAll(filepath.Dir(c.file.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.file.path, []byte(c.after), 0o644)
}
