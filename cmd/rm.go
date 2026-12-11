package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/spf13/cobra"

	"regman/internal/registry"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "rm <repository>:<tag>",
		Short: "Remove one explicit tag (Registry 3)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo, tag, ok := strings.Cut(args[0], ":")
			_, digestErr := v1.NewHash(args[0])
			if digestErr == nil || !ok || !registry.ValidRepo(repo) || !registry.ValidTag(tag) {
				return errors.New("use an explicit repository:tag")
			}
			c, err := cliClient()
			if err != nil {
				return err
			}
			removed, err := c.RemoveTag(cmd.Context(), repo, tag)
			if err != nil {
				return err
			}
			if removed {
				fmt.Fprintln(cmd.OutOrStdout(), "Removed tag", args[0])
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "Tag already absent:", args[0])
			}
			return nil
		},
	})
}
