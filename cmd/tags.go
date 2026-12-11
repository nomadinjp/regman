package cmd

import (
	"errors"

	"github.com/spf13/cobra"

	"regman/internal/registry"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "tags <repository>",
		Short: "List tags in a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !registry.ValidRepo(args[0]) {
				return errors.New("invalid repository name")
			}
			return list(cmd, args[0])
		},
	})
}
