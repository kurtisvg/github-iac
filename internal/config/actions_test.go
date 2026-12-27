package config

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestActionsParseAndMarshal(t *testing.T) {
	t.Parallel()

	t.Run("valid actions round-trips through Marshal and Parse", func(t *testing.T) {
		t.Parallel()
		input := "version: 1\nactions:\n  default_workflow_permissions: read\n  allow_create_and_approve_prs: false\n"
		cfg, err := Parse(".github/config.yaml", []byte(input))
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cfg.Actions == nil || cfg.Actions.DefaultWorkflowPermissions == nil ||
			*cfg.Actions.DefaultWorkflowPermissions != WorkflowPermissionsRead ||
			cfg.Actions.AllowCreateAndApprovePRs == nil || *cfg.Actions.AllowCreateAndApprovePRs {
			t.Fatalf("unexpected ActionsConfig: %+v", cfg.Actions)
		}

		out, err := Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		if !strings.Contains(string(out), "default_workflow_permissions: read") ||
			!strings.Contains(string(out), "allow_create_and_approve_prs: false") {
			t.Fatalf("unexpected YAML:\n%s", out)
		}

		writeCfg, err := Parse(".github/config.yaml", []byte("version: 1\nactions:\n  default_workflow_permissions: write\n"))
		if err != nil || *writeCfg.Actions.DefaultWorkflowPermissions != WorkflowPermissionsWrite ||
			WorkflowPermissionsWrite.String() != "write" {
			t.Fatalf("write round-trip got (%+v, %v)", writeCfg.Actions, err)
		}

		perm := WorkflowPermissionsRead
		if err := perm.UnmarshalYAML(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}); err == nil || perm != WorkflowPermissionsRead {
			t.Fatalf("perm after rejected empty value = (%v, %v)", perm, err)
		}
	})

	t.Run("null actions field is left unmanaged", func(t *testing.T) {
		t.Parallel()
		cfg, err := Parse(".github/config.yaml", []byte("version: 1\nactions:\n  default_workflow_permissions: null\n"))
		if err != nil || cfg.Actions == nil || cfg.Actions.DefaultWorkflowPermissions != nil {
			t.Fatalf("got (%+v, %v), want nil DefaultWorkflowPermissions", cfg, err)
		}
	})

	t.Run("zero-value WorkflowPermissions fails MarshalText", func(t *testing.T) {
		t.Parallel()
		var zero WorkflowPermissions
		if _, err := zero.MarshalText(); err == nil {
			t.Fatal("expected error for zero WorkflowPermissions")
		}
	})

	invalid := []struct {
		name, input, wantSubstr string
		wantLine                int
	}{
		{
			name:       "invalid permission value",
			input:      "version: 1\nactions:\n  default_workflow_permissions: admin\n",
			wantSubstr: "expected read or write",
			wantLine:   3,
		},
		{
			name:       "wrong case permission",
			input:      "version: 1\nactions:\n  default_workflow_permissions: READ\n",
			wantSubstr: "expected read or write",
			wantLine:   3,
		},
		{
			name:       "non-string permission",
			input:      "version: 1\nactions:\n  default_workflow_permissions: 123\n",
			wantSubstr: "must be a string",
			wantLine:   3,
		},
		{
			name:       "quoted yes on bool",
			input:      "version: 1\nactions:\n  allow_create_and_approve_prs: \"yes\"\n",
			wantSubstr: "must be a boolean",
			wantLine:   3,
		},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(".github/config.yaml", []byte(tc.input))
			var valErrs ValidationErrors
			if !errors.As(err, &valErrs) || len(valErrs) == 0 {
				t.Fatalf("expected ValidationErrors, got %v", err)
			}
			for _, ve := range valErrs {
				if (tc.wantLine == 0 || ve.Line == tc.wantLine) &&
					strings.Contains(ve.Message, tc.wantSubstr) {
					return
				}
			}
			t.Errorf("no error matched (line=%d, substr=%q); got:\n%s",
				tc.wantLine, tc.wantSubstr, valErrs.Error())
		})
	}
}
