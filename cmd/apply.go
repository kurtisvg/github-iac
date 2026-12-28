package cmd

import (
	"fmt"
	"io"

	"github.com/kurtisvg/github-iac/internal/github"
	"github.com/spf13/cobra"
)

type applyOptions struct {
	configPath      string
	repo            string
	skipOwnersCheck bool
	clientOpts      []github.Option
}

func newApplyCommand(clientOpts ...github.Option) *cobra.Command {
	opts := applyOptions{clientOpts: clientOpts}
	c := &cobra.Command{
		Use:   "apply",
		Short: "Apply changes to repository settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runApply(cmd, opts)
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

func runApply(cmd *cobra.Command, opts applyOptions) error {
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
	if _, err := io.WriteString(cmd.OutOrStdout(), formatChangeSet(cs)); err != nil {
		return err
	}
	if cs.Empty() {
		return nil
	}

	if err := client.Apply(cmd.Context(), cs); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Applied changes to %s.\n", cs.Repo)
	return err
}
