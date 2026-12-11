package cmd

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"regman/internal/web"
)

func init() {
	var listen string
	c := &cobra.Command{
		Use:   "serve",
		Short: "Open the Registry web management service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			l, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			defer l.Close()
			e, err := endpoint()
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Regman listening on http://%s\n", l.Addr())
			srv := &http.Server{
				Handler:           web.New(ctx, e),
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       30 * time.Second,
				IdleTimeout:       time.Minute,
			}
			go func() { <-ctx.Done(); srv.Close() }()
			err = srv.Serve(l)
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		},
	}
	c.Flags().StringVar(&listen, "listen", "127.0.0.1:8080", "Web listen address")
	rootCmd.AddCommand(c)
}
