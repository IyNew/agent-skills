package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "watchdog",
	Short: "Monitor log files for errors, staleness, or job completion and send push notifications via Bark.",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		return nil // config resolution delegated to config.go
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	},
}

var cfgFile string

func init() {
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "Path to watchdog config file (default: ./.watchdogrc)")
	rootCmd.CompletionOptions.DisableDefaultCmd = true

	// setup-token
	setupTokenCmd := &cobra.Command{
		Use:   "setup-token <token>",
		Short: "Save Bark token and send test notification",
		Args:  cobra.ExactArgs(1),
		RunE:  handleSetupToken,
	}
	rootCmd.AddCommand(setupTokenCmd)

	// create
	createCmd := &cobra.Command{
		Use:   "create <name> <logfile>",
		Short: "Create a new watchdog session",
		Args:  cobra.ExactArgs(2),
		RunE:  handleCreate,
	}
	createCmd.Flags().Int("interval", 30, "Polling interval in seconds (default: 30)")
	createCmd.Flags().Int("staleness", 5, "Staleness threshold in minutes (default: 5)")
	createCmd.Flags().String("patterns", "", "Comma-separated regex patterns for error detection (default: ERROR,FATAL,Exception,Traceback,FAILED,CRITICAL)")
	createCmd.Flags().String("llm-url", "", "OpenAI-compatible LLM endpoint URL")
	createCmd.Flags().String("llm-model", "", "LLM model name (e.g. llama3.2, gpt-4, claude-3-opus)")
	createCmd.Flags().String("llm-key", "", "API key for the LLM endpoint")
	createCmd.Flags().String("llm-instruction", "", "Natural-language description of what events should trigger a notification (required when --llm-url is set)")
	rootCmd.AddCommand(createCmd)

	// remove
	removeCmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a watchdog session and kill its daemon",
		Args:  cobra.ExactArgs(1),
		RunE:  handleRemove,
	}
	rootCmd.AddCommand(removeCmd)

	// list
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all watchdog sessions",
		Args:  cobra.NoArgs,
		RunE:  handleList,
	}
	rootCmd.AddCommand(listCmd)

	// start
	startCmd := &cobra.Command{
		Use:   "start <name>",
		Short: "Start daemon for an existing session",
		Args:  cobra.ExactArgs(1),
		RunE:  handleStart,
	}
	rootCmd.AddCommand(startCmd)

	// stop
	stopCmd := &cobra.Command{
		Use:   "stop <name>",
		Short: "Stop daemon for a session",
		Args:  cobra.ExactArgs(1),
		RunE:  handleStop,
	}
	rootCmd.AddCommand(stopCmd)

	// show
	showCmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show detailed session information",
		Args:  cobra.ExactArgs(1),
		RunE:  handleShow,
	}
	rootCmd.AddCommand(showCmd)

	// daemon (internal)
	daemonCmd := &cobra.Command{
		Use:   "daemon <name>",
		Short: "(internal) Run daemon polling loop",
		Args:  cobra.ExactArgs(1),
		RunE:  handleDaemon,
	}
	rootCmd.AddCommand(daemonCmd)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
