package config

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v4"
)

// WorkflowPermissions controls the default permissions granted to GITHUB_TOKEN
// in GitHub Actions workflows. Use ParseWorkflowPermissions to construct one.
type WorkflowPermissions struct{ value string }

// Predefined workflow permission levels.
var (
	WorkflowPermissionsRead  = WorkflowPermissions{value: "read"}
	WorkflowPermissionsWrite = WorkflowPermissions{value: "write"}
)

// ParseWorkflowPermissions accepts only "read" or "write".
func ParseWorkflowPermissions(raw string) (WorkflowPermissions, error) {
	switch raw {
	case "read", "write":
		return WorkflowPermissions{value: raw}, nil
	default:
		return WorkflowPermissions{}, fmt.Errorf(
			"invalid default_workflow_permissions %q: expected read or write",
			raw,
		)
	}
}

// String returns the enum string value.
func (p WorkflowPermissions) String() string { return p.value }

// MarshalText encodes a validated WorkflowPermissions value, rejecting zero.
func (p WorkflowPermissions) MarshalText() ([]byte, error) {
	if _, err := ParseWorkflowPermissions(p.value); err != nil {
		return nil, err
	}
	return []byte(p.value), nil
}

// UnmarshalYAML strictly decodes a YAML string scalar into WorkflowPermissions.
func (p *WorkflowPermissions) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("default_workflow_permissions must be a string")
	}
	parsed, err := ParseWorkflowPermissions(n.Value)
	if err != nil {
		return err
	}
	*p = parsed
	return nil
}

// ActionsConfig holds managed GitHub Actions repository settings.
type ActionsConfig struct {
	DefaultWorkflowPermissions *WorkflowPermissions `yaml:"default_workflow_permissions,omitempty"`
	AllowCreateAndApprovePRs   *Bool                `yaml:"allow_create_and_approve_prs,omitempty"`
}
