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
	var listen, authMode string
	c := &cobra.Command{
		Use:   "serve",
		Short: "Open the Registry web management service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if authMode != "local" && authMode != "web" {
				return errors.New("--auth must be local or web")
			}
			addr, err := net.ResolveTCPAddr("tcp", listen)
			if err != nil {
				return err
			}
			if authMode == "local" && !addr.IP.IsLoopback() {
				return errors.New("local sign-in requires a loopback listener; use --auth web for remote access")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			l, err := net.ListenTCP("tcp", addr)
			if err != nil {
				return err
			}
			defer l.Close()
			var handler http.Handler
			if authMode == "local" {
				c, err := cliClient()
				if err != nil {
					return err
				}
				if _, err := c.List(ctx, "", ""); err != nil {
					return fmt.Errorf("cannot read registry catalog with CLI credentials (check regman configuration or docker login): %w", err)
				}
				handler = web.NewLocal(ctx, c, l.Addr().String(), cmd.ErrOrStderr())
			} else {
				e, err := endpoint()
				if err != nil {
					return err
				}
				handler = web.New(ctx, e)
				fmt.Fprintf(cmd.ErrOrStderr(), "Regman listening on http://%s\n", l.Addr())
			}
			srv := &http.Server{
				Handler:           handler,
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
	c.Flags().StringVar(&authMode, "auth", "local", "Sign-in mode: local (CLI credentials and one-time link) or web (Registry login form)")
	c.Flags().StringVar(&listen, "listen", "127.0.0.1:8080", "Web listen address")
	rootCmd.AddCommand(c)
}
