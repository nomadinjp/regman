package cmd

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"regman/internal/registry"
)

var (
	cfgFile string
	Version = "dev"
)

var rootCmd = &cobra.Command{
	Use:           "regman",
	Short:         "A simple Docker Registry manager",
	Long:          "A tool for managing private Docker registries. Configurable via flags, ENV, or config file (~/.regman.yaml).",
	Version:       Version,
	SilenceErrors: true,
	SilenceUsage:  true,
}

func Execute() error {
	return rootCmd.Execute()
}

func init() {
	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is $HOME/.regman.yaml)")
	rootCmd.PersistentFlags().String("registry", "", "Registry URL (e.g., https://my-registry.com)")
	rootCmd.PersistentFlags().String("user", "", "Registry username")
	rootCmd.PersistentFlags().String("pass", "", "Registry password")
	rootCmd.PersistentFlags().Bool("insecure", false, "Allow HTTP or skip TLS verification")

	// Bind flags to viper
	viper.BindPFlag("registry", rootCmd.PersistentFlags().Lookup("registry"))
	viper.BindPFlag("user", rootCmd.PersistentFlags().Lookup("user"))
	viper.BindPFlag("pass", rootCmd.PersistentFlags().Lookup("pass"))
	viper.BindPFlag("insecure", rootCmd.PersistentFlags().Lookup("insecure"))
}

func initConfig() {
	if cfgFile != "" {
		viper.SetConfigFile(cfgFile)
	} else {
		home, err := os.UserHomeDir()
		cobra.CheckErr(err)

		viper.AddConfigPath(home)
		viper.SetConfigType("yaml")
		viper.SetConfigName(".regman")
	}

	viper.SetEnvPrefix("REGMAN")
	viper.AutomaticEnv() // Read REGMAN_REGISTRY, etc.

	// If a config file is found, read it in.
	if err := viper.ReadInConfig(); err == nil {
		// Silently ignore if config file not found, but report other errors
	}
}

func endpoint() (registry.Endpoint, error) {
	return registry.Parse(viper.GetString("registry"), viper.GetBool("insecure"))
}

func cliClient() (*registry.Client, error) {
	e, err := endpoint()
	if err != nil {
		return nil, err
	}
	return e.CLI(viper.GetString("user"), viper.GetString("pass"))
}
