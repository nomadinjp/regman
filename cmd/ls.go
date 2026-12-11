package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func list(cmd *cobra.Command, repo string) error {
	c, err := cliClient()
	if err != nil {
		return err
	}
	cursor := ""
	for {
		page, err := c.List(cmd.Context(), repo, cursor)
		if err != nil {
			return err
		}
		for _, item := range page.Items {
			fmt.Fprintln(cmd.OutOrStdout(), item)
		}
		cursor = page.Next
		if cursor == "" {
			return nil
		}
	}
}

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List repositories",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return list(cmd, "") },
	})
}
