package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/kurtisvg/github-iac/internal/config"
	"github.com/spf13/cobra"
)

const defaultConfigPath = ".github/config.yaml"

type lintOptions struct {
	configPath string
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
	return c
}

func runLint(cmd *cobra.Command, opts lintOptions) error {
	if _, err := loadConfig(cmd, opts.configPath); err != nil {
		return err
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "OK: %q is valid.\n", opts.configPath)
	return err
}

func loadConfig(cmd *cobra.Command, configPath string) (config.Config, error) {
	if cmd.Flags().Changed("config") && strings.TrimSpace(configPath) == "" {
		return config.Config{}, errors.New("--config must not be empty")
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		var valErrs config.ValidationErrors
		if errors.As(err, &valErrs) {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), valErrs.Error())
			noun := "errors"
			if len(valErrs) == 1 {
				noun = "error"
			}
			return config.Config{}, fmt.Errorf("lint failed with %d %s", len(valErrs), noun)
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
	return cfg, nil
}
