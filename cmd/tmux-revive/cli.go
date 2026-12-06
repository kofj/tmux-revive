package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/kofj/tmux-revive/internal/snapshot"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

var errBusy = errors.New("sessions still running")

type commandError struct{ error }

func (err commandError) Unwrap() error { return err.error }

func run(args []string, in io.Reader, out, errOut io.Writer) int {
	root := newRootCommand()
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(errOut)
	if len(args) == 0 {
		root.InitDefaultHelpFlag()
		root.InitDefaultHelpCmd()
		root.InitDefaultCompletionCmd()
		fmt.Fprint(errOut, root.UsageString())
		return 2
	}

	root.SetArgs(legacyArgs(root, args))
	err := root.Execute()
	if err == nil {
		return 0
	}
	if errors.Is(err, errBusy) {
		return 1
	}
	fmt.Fprintln(errOut, "tmux-revive:", err)
	var actionErr commandError
	if errors.As(err, &actionErr) {
		return 1
	}
	return 2
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "tmux-revive",
		Short:         "Save and restore tmux sessions",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	saveCmd := newCommand("save", "s", "Save a snapshot of tmux sessions", func(cmd *cobra.Command, cfg *viper.Viper) error {
		return save(cfg.GetString("socket"), cfg.GetString("file"), cfg.GetBool("quiet"), cmd.ErrOrStderr())
	})
	addSnapshotFlags(saveCmd)
	saveCmd.Flags().BoolP("quiet", "q", false, "Suppress messages when there is nothing to save")

	restoreCmd := newCommand("restore", "r", "Restore tmux sessions from a snapshot", func(cmd *cobra.Command, cfg *viper.Viper) error {
		return restore(cfg.GetString("socket"), cfg.GetString("file"), cfg.GetBool("dry-run"), cmd.OutOrStdout())
	})
	addSnapshotFlags(restoreCmd)
	restoreCmd.Flags().BoolP("dry-run", "n", false, "Print tmux commands without executing")

	showCmd := newCommand("show", "sh", "Show the saved sessions and pane commands", func(cmd *cobra.Command, cfg *viper.Viper) error {
		return show(cfg.GetString("file"), cmd.OutOrStdout())
	})
	addFileFlag(showCmd)

	statusCmd := newCommand("status", "st", "Check whether any agent sessions are busy", func(cmd *cobra.Command, cfg *viper.Viper) error {
		return status(cfg.GetString("socket"), cfg.GetString("file"), cmd.OutOrStdout())
	})
	addSnapshotFlags(statusCmd)

	shutdownCmd := newCommand("shutdown", "sd", "Save a snapshot and shut down tmux", func(cmd *cobra.Command, cfg *viper.Viper) error {
		return shutdown(cfg.GetString("socket"), cfg.GetString("file"), cfg.GetBool("force"), cfg.GetBool("yes"),
			cfg.GetDuration("timeout"), cmd.InOrStdin(), cmd.OutOrStdout())
	})
	addSnapshotFlags(shutdownCmd)
	shutdownCmd.Flags().BoolP("force", "F", false, "Shut down even if sessions are still running")
	shutdownCmd.Flags().BoolP("yes", "y", false, "Skip confirmation")
	shutdownCmd.Flags().DurationP("timeout", "t", 10*time.Second, "How long to wait for foreground processes to exit")

	installCmd := newCommand("install", "i", "Install periodic background saves", func(cmd *cobra.Command, cfg *viper.Viper) error {
		interval := cfg.GetInt("interval")
		if err := validateInterval(interval); err != nil {
			return err
		}
		return installService(cfg.GetString("socket"), cfg.GetString("file"), interval, cmd.OutOrStdout())
	})
	addSnapshotFlags(installCmd)
	addIntervalFlag(installCmd)

	uninstallCmd := newCommand("uninstall", "u", "Remove periodic background saves", func(cmd *cobra.Command, _ *viper.Viper) error {
		return uninstallService(cmd.OutOrStdout())
	})

	watchCmd := newCommand("watch", "w", "Save snapshots periodically in the foreground", func(cmd *cobra.Command, cfg *viper.Viper) error {
		interval := cfg.GetInt("interval")
		if err := validateInterval(interval); err != nil {
			return err
		}
		socket, file := cfg.GetString("socket"), cfg.GetString("file")
		errOut := cmd.ErrOrStderr()
		return watchSnapshots(cmd.Context(), time.Duration(interval)*time.Second, errOut, func() error {
			return save(socket, file, true, errOut)
		})
	})
	addSnapshotFlags(watchCmd)
	addIntervalFlag(watchCmd)

	root.AddCommand(saveCmd, restoreCmd, showCmd, statusCmd, shutdownCmd, installCmd, uninstallCmd, watchCmd)
	return root
}

func newCommand(name, alias, description string, action func(*cobra.Command, *viper.Viper) error) *cobra.Command {
	return &cobra.Command{
		Use:               name,
		Aliases:           []string{alias},
		Short:             description,
		Args:              cobra.NoArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := viper.New()
			if err := cfg.BindPFlags(cmd.Flags()); err != nil {
				return err
			}
			if cmd.Flags().Lookup("socket") != nil {
				if err := cfg.BindEnv("socket", "TMUX_REVIVE_SOCKET"); err != nil {
					return err
				}
			}
			if err := action(cmd, cfg); err != nil {
				return commandError{err}
			}
			return nil
		},
	}
}

func addSnapshotFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("socket", "s", currentTmuxSocket(), "tmux socket path (defaults to $TMUX_REVIVE_SOCKET, current $TMUX, then snapshot)")
	addFileFlag(cmd)
}

func addFileFlag(cmd *cobra.Command) {
	cmd.Flags().StringP("file", "f", snapshot.DefaultPath(), "Snapshot file")
}

func addIntervalFlag(cmd *cobra.Command) {
	cmd.Flags().IntP("interval", "i", 60, "Save interval in seconds")
}

func validateInterval(interval int) error {
	const maxInterval = (1<<63 - 1) / int64(time.Second)
	if interval <= 0 || int64(interval) > maxInterval {
		return fmt.Errorf("--interval must be between 1 and %d seconds", maxInterval)
	}
	return nil
}

// Convert Go flag's old single-dash long options without rewriting option values.
func legacyArgs(root *cobra.Command, args []string) []string {
	cmd, _, err := root.Find(args[:1])
	if err != nil || cmd == root {
		return args
	}
	cmd.InitDefaultHelpFlag()
	flags := cmd.Flags()
	normalized := append([]string(nil), args...)
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimPrefix(arg, "-"), "=")
		var option *pflag.Flag
		switch {
		case strings.HasPrefix(name, "-"):
			option = flags.Lookup(name[1:])
		case len(name) > 1 && flags.Lookup(name) != nil:
			option = flags.Lookup(name)
			normalized[i] = "-" + arg
		default:
			// In a group of short flags, the first flag taking a value
			// consumes the rest of the group or the next argument.
			for j := 0; j < len(name); j++ {
				option = flags.ShorthandLookup(name[j : j+1])
				if option == nil || option.NoOptDefVal == "" {
					hasValue = hasValue || j < len(name)-1
					break
				}
			}
		}
		if option != nil && option.NoOptDefVal == "" && !hasValue {
			i++
		}
	}
	return normalized
}
