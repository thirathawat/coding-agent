// Package skill loads the instructions that a project has for special tasks.
package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"github.com/thirathawat/coding-agent/internal/agent"
	"github.com/thirathawat/coding-agent/internal/tool"
)

// ToolName is the name of the tool with which Claude loads a skill.
const ToolName = "load_skill"

// directory has a directory for each skill of the project.
var directory = filepath.Join(".claude", "skills")

// Skill has the instructions for a kind of task.
type Skill struct {
	// Name is the name of the skill's directory.
	Name string
	// description says when to use the skill.
	description string
	// isForUserOnly is set if Claude may not load the skill itself.
	isForUserOnly bool
	instructions  string
}

// Skills are the skills of a project.
type Skills []Skill

// Load returns the skills of a project by name. If it can't load some of them, it returns the others with an
// error.
func Load(project tool.Project) (Skills, error) {
	names, err := project.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the skills: %w", err)
	}

	var skills Skills
	var problems []error
	for _, name := range names {
		path := filepath.Join(directory, name, "SKILL.md")
		content, err := project.ReadText(path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		var loaded Skill
		if err == nil {
			loaded, err = parse(name, content)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("load the skill %s: %w", path, err))
			continue
		}
		skills = append(skills, loaded)
	}
	return skills, errors.Join(problems...)
}

// parts matches the fields and the instructions in a SKILL.md file.
var parts = regexp.MustCompile(`(?ms)\A---[ \t]*\n(.*?)^---[ \t]*$(.*)`)

func parse(name, content string) (Skill, error) {
	match := parts.FindStringSubmatch(strings.ReplaceAll(content, "\r\n", "\n"))
	if match == nil {
		return Skill{}, errors.New("the file must start with fields between two lines of ---")
	}
	var fields struct {
		Description            string `yaml:"description"`
		DisableModelInvocation bool   `yaml:"disable-model-invocation"`
	}
	if err := yaml.Unmarshal([]byte(match[1]), &fields); err != nil {
		return Skill{}, err
	}
	description := strings.Join(strings.Fields(fields.Description), " ")
	if description == "" {
		return Skill{}, errors.New("the description is missing")
	}
	return Skill{
		Name:          name,
		description:   description,
		isForUserOnly: fields.DisableModelInvocation,
		instructions:  strings.TrimSpace(match[2]),
	}, nil
}

// Catalog lists the skills that Claude can load, one in each line.
func (s Skills) Catalog() string {
	var catalog strings.Builder
	for _, skill := range s {
		if !skill.isForUserOnly {
			fmt.Fprintf(&catalog, "- %s: %s\n", skill.Name, skill.description)
		}
	}
	return catalog.String()
}

// Expand returns the instructions for a prompt that starts with / and the name of a skill. The rest of the
// prompt is the arguments. Other prompts stay as they are.
func (s Skills) Expand(prompt string) string {
	command, isCommand := strings.CutPrefix(prompt, "/")
	if !isCommand {
		return prompt
	}
	name := command
	if end := strings.IndexAny(command, " \t\n"); end >= 0 {
		name = command[:end]
	}
	i := s.index(name)
	if i < 0 {
		return prompt
	}
	return s[i].fill(strings.TrimSpace(command[len(name):]))
}

func (s Skills) index(name string) int {
	return slices.IndexFunc(s, func(skill Skill) bool { return skill.Name == name })
}

// Tool returns the tool with which Claude loads a skill.
func (s Skills) Tool() agent.Tool {
	return agent.Tool{
		Name:        ToolName,
		Description: "Load the instructions of a skill, to follow them.",
		Parameters: []agent.Parameter{
			{Name: "name", Type: agent.String, Description: "Name of the skill", IsRequired: true},
			{
				Name:        "arguments",
				Type:        agent.String,
				Description: "What to use the skill for, if its instructions need it",
			},
		},
		Plan: func(input json.RawMessage) (agent.Action, error) {
			var arguments struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			}
			if err := json.Unmarshal(input, &arguments); err != nil {
				return agent.Action{}, err
			}
			i := s.index(arguments.Name)
			if i < 0 {
				return agent.Action{}, fmt.Errorf("there is no skill named %s", arguments.Name)
			}
			if s[i].isForUserOnly {
				return agent.Action{}, fmt.Errorf("only the user can start the skill %s", arguments.Name)
			}
			return agent.Action{
				Summary: "Use the skill " + arguments.Name,
				Run:     func(context.Context) (string, error) { return s[i].fill(arguments.Arguments), nil },
			}, nil
		},
	}
}

// placeholder matches the places for all arguments, or for one of them, counted from 0.
var placeholder = regexp.MustCompile(`\$ARGUMENTS\[(\d+)\]|\$(\d+)|\$ARGUMENTS`)

// fill returns the instructions with the arguments, after a note that says where the files of the skill are.
func (s Skill) fill(arguments string) string {
	words := strings.Fields(arguments)
	hasPlaceholder := false
	instructions := placeholder.ReplaceAllStringFunc(s.instructions, func(match string) string {
		hasPlaceholder = true
		if match == "$ARGUMENTS" {
			return arguments
		}
		groups := placeholder.FindStringSubmatch(match)
		i, err := strconv.Atoi(groups[1] + groups[2])
		if err != nil || i >= len(words) {
			return ""
		}
		return words[i]
	})
	if !hasPlaceholder && arguments != "" {
		instructions += "\n\nArguments: " + arguments
	}
	return fmt.Sprintf("Follow the instructions of the skill %s. Paths in them are relative to %s.\n\n%s",
		s.Name, filepath.Join(directory, s.Name), instructions)
}
