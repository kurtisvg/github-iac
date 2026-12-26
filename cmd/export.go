package cmd

import (
	"github.com/kurtisvg/github-iac/internal/config"
	"github.com/kurtisvg/github-iac/internal/github"
	"github.com/spf13/cobra"
)

type exportOptions struct {
	repo       string
	clientOpts []github.Option
}

func newExportCommand(clientOpts ...github.Option) *cobra.Command {
	opts := exportOptions{clientOpts: clientOpts}
	c := &cobra.Command{
		Use:   "export",
		Short: "Export live repository settings as YAML",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runExport(cmd, opts)
		},
	}
	c.Flags().StringVar(&opts.repo, "repo", "", "Target repository (owner/name; defaults to GITHUB_REPOSITORY)")
	return c
}

func runExport(cmd *cobra.Command, opts exportOptions) error {
	client, err := newGitHubClient(cmd, opts.repo, opts.clientOpts)
	if err != nil {
		return err
	}

	cfg, err := client.Export(cmd.Context())
	if err != nil {
		return err
	}

	out, err := config.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = cmd.OutOrStdout().Write(out)
	return err
}
