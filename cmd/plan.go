package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kurtisvg/github-iac/internal/github"
	"github.com/spf13/cobra"
)

type planOptions struct {
	configPath      string
	repo            string
	skipOwnersCheck bool
	clientOpts      []github.Option
}

func newPlanCommand(clientOpts ...github.Option) *cobra.Command {
	opts := planOptions{clientOpts: clientOpts}
	c := &cobra.Command{
		Use:   "plan",
		Short: "Preview changes to repository settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPlan(cmd, opts)
		},
	}
	c.Flags().StringVar(&opts.configPath, "config", defaultConfigPath, "Path to config file")
	c.Flags().StringVar(&opts.repo, "repo", "", "Target repository (owner/name; defaults to GITHUB_REPOSITORY)")
	c.Flags().BoolVar(
		&opts.skipOwnersCheck,
		"dangerous-skip-owners-check",
		false,
		"Skip CODEOWNERS check in GitHub Actions (dangerous)",
	)
	return c
}

func runPlan(cmd *cobra.Command, opts planOptions) error {
	cfg, err := loadConfig(cmd, opts.configPath, opts.skipOwnersCheck)
	if err != nil {
		return err
	}

	client, err := newGitHubClient(cmd, opts.repo, opts.clientOpts)
	if err != nil {
		return err
	}

	cs, err := client.Plan(cmd.Context(), cfg)
	if err != nil {
		return err
	}
	_, err = io.WriteString(cmd.OutOrStdout(), formatChangeSet(cs))
	return err
}

func newGitHubClient(cmd *cobra.Command, repoFlag string, clientOpts []github.Option) (*github.Client, error) {
	repo, err := resolveRepo(cmd, repoFlag)
	if err != nil {
		return nil, err
	}

	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		return nil, errors.New("GITHUB_TOKEN environment variable is required")
	}

	return github.New(token, repo, clientOpts...)
}

// resolveRepo selects the target repository from --repo first, then
// GITHUB_REPOSITORY. An explicit empty --repo fails instead of falling back.
func resolveRepo(cmd *cobra.Command, flagValue string) (github.Repo, error) {
	if cmd.Flags().Changed("repo") {
		raw := strings.TrimSpace(flagValue)
		if raw == "" {
			return github.Repo{}, errors.New("--repo must not be empty")
		}
		return github.ParseRepo(raw)
	}
	if envRepo := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY")); envRepo != "" {
		repo, err := github.ParseRepo(envRepo)
		if err != nil {
			return github.Repo{}, fmt.Errorf("invalid GITHUB_REPOSITORY: %w", err)
		}
		return repo, nil
	}
	return github.Repo{}, errors.New("repository is required (pass --repo owner/name or set GITHUB_REPOSITORY)")
}

func formatChangeSet(cs github.ChangeSet) string {
	if cs.Empty() {
		return fmt.Sprintf("No changes for %s.\n", cs.Repo)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Plan for %s:\n", cs.Repo)
	for _, ch := range cs.Changes {
		fmt.Fprintf(&b, "  %s\n", ch)
	}
	return b.String()
}
