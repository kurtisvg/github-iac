// Package cmd defines the gh-iac command-line interface.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kurtisvg/github-iac/internal/version"
	"github.com/spf13/cobra"
)

// Execute runs the root command and returns the process exit code.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := NewCommand().ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "gh-iac:", err)
		return 1
	}
	return 0
}

// NewCommand returns the root gh-iac command.
func NewCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "gh-iac",
		Short:         "Manage GitHub repository settings from .github/config.yaml",
		Version:       version.Version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetVersionTemplate("gh-iac {{.Version}}\n")
	root.AddCommand(newLintCommand(), newPlanCommand(), newApplyCommand(), newExportCommand())
	return root
}
