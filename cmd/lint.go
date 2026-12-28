package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/kurtisvg/github-iac/internal/config"
	"github.com/kurtisvg/github-iac/internal/github"
	"github.com/spf13/cobra"
)

const defaultConfigPath = ".github/config.yaml"

type lintOptions struct {
	configPath      string
	skipOwnersCheck bool
}

func newLintCommand() *cobra.Command {
	var opts lintOptions
	c := &cobra.Command{
		Use:   "lint",
		Short: "Validate .github/config.yaml",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLint(cmd, opts)
		},
	}
	c.Flags().StringVar(&opts.configPath, "config", defaultConfigPath, "Path to config file")
	c.Flags().BoolVar(
		&opts.skipOwnersCheck,
		"dangerous-skip-owners-check",
		false,
		"Skip CODEOWNERS check in GitHub Actions (dangerous)",
	)
	return c
}

func runLint(cmd *cobra.Command, opts lintOptions) error {
	if _, err := loadConfig(cmd, opts.configPath, opts.skipOwnersCheck); err != nil {
		return err
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "OK: %q is valid.\n", opts.configPath)
	return err
}

func loadConfig(cmd *cobra.Command, configPath string, skipOwnersCheck bool) (config.Config, error) {
	if cmd.Flags().Changed("config") && strings.TrimSpace(configPath) == "" {
		return config.Config{}, errors.New("--config must not be empty")
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		if formatted, ok := formatValidationErrors(cmd, err); ok {
			return config.Config{}, formatted
		}
		if errors.Is(err, fs.ErrNotExist) {
			if !cmd.Flags().Changed("config") {
				return config.Config{}, fmt.Errorf(
					"config file %q not found (pass --config to specify another path)",
					configPath,
				)
			}
			return config.Config{}, fmt.Errorf("config file %q not found", configPath)
		}
		return config.Config{}, err
	}

	if err := checkGitHubActionsCodeowners(cmd, configPath, skipOwnersCheck); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

func checkGitHubActionsCodeowners(cmd *cobra.Command, configPath string, skip bool) error {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return nil
	}
	if skip {
		_, _ = fmt.Fprintln(
			cmd.ErrOrStderr(),
			"warning: skipping CODEOWNERS check (--dangerous-skip-owners-check)",
		)
		return nil
	}

	envRepo := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY"))
	if envRepo == "" {
		return errors.New(
			"GITHUB_REPOSITORY is required for CODEOWNERS check when GITHUB_ACTIONS=true (pass --dangerous-skip-owners-check to override)",
		)
	}
	if _, err := github.ParseRepo(envRepo); err != nil {
		return fmt.Errorf("invalid GITHUB_REPOSITORY: %w", err)
	}

	workflowRef := strings.TrimSpace(os.Getenv("GITHUB_WORKFLOW_REF"))
	if workflowRef == "" {
		return errors.New(
			"GITHUB_WORKFLOW_REF is required for CODEOWNERS check when GITHUB_ACTIONS=true (pass --dangerous-skip-owners-check to override)",
		)
	}

	paths := []string{configPath}
	wfPath, inCurrentRepo, err := parseWorkflowRef(workflowRef, envRepo)
	if err != nil {
		return err
	}
	if inCurrentRepo {
		paths = append(paths, wfPath)
	}

	if err := config.CheckCodeowners(".", paths...); err != nil {
		if formatted, ok := formatValidationErrors(cmd, err); ok {
			return formatted
		}
		return err
	}
	return nil
}

// parseWorkflowRef extracts the repository-relative workflow path from
// GITHUB_WORKFLOW_REF ("owner/repo/path@ref"). When the workflow belongs to
// another repository (such as an org-level required workflow), it returns
// inCurrentRepo=false without error.
func parseWorkflowRef(raw, currentRepo string) (string, bool, error) {
	owner, rest, ok := strings.Cut(raw, "/")
	if !ok || owner == "" {
		return "", false, fmt.Errorf("invalid GITHUB_WORKFLOW_REF %q: expected owner/repo/path@ref", raw)
	}
	repo, pathAndRef, ok := strings.Cut(rest, "/")
	if !ok || repo == "" {
		return "", false, fmt.Errorf("invalid GITHUB_WORKFLOW_REF %q: expected owner/repo/path@ref", raw)
	}

	idx := strings.Index(pathAndRef, "@refs/")
	if idx == -1 {
		idx = strings.LastIndex(pathAndRef, "@")
	}
	if idx <= 0 || idx == len(pathAndRef)-1 {
		return "", false, fmt.Errorf("invalid GITHUB_WORKFLOW_REF %q: expected owner/repo/path@ref", raw)
	}

	if !strings.EqualFold(owner+"/"+repo, currentRepo) {
		return "", false, nil
	}
	return pathAndRef[:idx], true, nil
}

func formatValidationErrors(cmd *cobra.Command, err error) (error, bool) {
	var valErrs config.ValidationErrors
	if !errors.As(err, &valErrs) {
		return nil, false
	}
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), valErrs.Error())
	noun := "errors"
	if len(valErrs) == 1 {
		noun = "error"
	}
	return fmt.Errorf("lint failed with %d %s", len(valErrs), noun), true
}
