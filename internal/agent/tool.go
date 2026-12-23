package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Tool is something that Claude can ask the agent to do.
type Tool struct {
	Name        string
	Description string
	Parameters  []Parameter
	// Plan reads the input of one call, which has all required parameters, and returns what the call would
	// do. It changes nothing itself.
	Plan func(input json.RawMessage) (Action, error)
}

// Parameter is a value in the input of a tool.
type Parameter struct {
	Name        string
	Type        ParameterType
	Description string
	IsRequired  bool
}

// ParameterType is the JSON Schema type of a parameter.
type ParameterType string

// The types that parameters can have.
const (
	String  ParameterType = "string"
	Integer ParameterType = "integer"
)

// Action is one call of a tool that's ready to run.
type Action struct {
	// Summary describes the action to the user in one line.
	Summary string
	// Permission is nil if the action may run without asking the user.
	Permission *Permission
	// Run performs the action and returns the result for Claude.
	Run func(ctx context.Context) (string, error)
}

// Permission is what the user has to allow before an action runs.
type Permission struct {
	// Scope says what the user allows for the rest of the session, as in "Allow the agent to ...". Actions
	// with the same scope share the permission.
	Scope string
	// Preview shows what the summary leaves out, such as the changes in a file. It can be empty.
	Preview string
}

// Decision is the user's answer to a request for permission.
type Decision int

// The answers that the user can give.
const (
	Deny Decision = iota
	AllowOnce
	// AllowSession allows the scope of the permission until the agent ends.
	AllowSession
)

// definition describes the tool to the API.
func (t Tool) definition() anthropic.BetaToolUnionParam {
	properties := map[string]any{}
	var required []string
	for _, parameter := range t.Parameters {
		properties[parameter.Name] = map[string]any{"type": parameter.Type, "description": parameter.Description}
		if parameter.IsRequired {
			required = append(required, parameter.Name)
		}
	}
	return anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
		Name:        t.Name,
		Description: anthropic.String(t.Description),
		InputSchema: anthropic.BetaToolInputSchemaParam{Properties: properties, Required: required},
	}}
}

// plan returns the action for an input that Claude wrote, which can be incomplete.
func (t Tool) plan(input json.RawMessage) (Action, error) {
	var given map[string]any
	if err := json.Unmarshal(input, &given); err != nil {
		return Action{}, fmt.Errorf("read the input: %w", err)
	}
	for _, parameter := range t.Parameters {
		if parameter.IsRequired && given[parameter.Name] == nil {
			return Action{}, fmt.Errorf("the parameter %s is missing", parameter.Name)
		}
	}
	return t.Plan(input)
}
