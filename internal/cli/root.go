// Package cli wires the cacheblame command-line interface. Command logic lives
// in plain functions; cobra only parses arguments and routes output.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
)

// errUsageShown reports that usage was already written to stderr; Run maps it
// to exit 1 without an additional "Error:" line.
var errUsageShown = errors.New("usage shown")

// NewRootCmd builds the root command. Requested output (reports, help,
// version) goes to stdout; usage for invalid invocations and errors go to
// stderr.
func NewRootCmd(info buildinfo.Info, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "cacheblame",
		Short:         "Explain why your Docker build cache missed",
		Version:       info.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		// A bare invocation is not a request for help: print usage to
		// stderr and fail. Args stays unset so cobra still rejects
		// unknown commands.
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := io.WriteString(cmd.ErrOrStderr(), cmd.UsageString()); err != nil {
				return err
			}
			return errUsageShown
		},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetVersionTemplate(versionLine(info))
	root.SetHelpCommand(newHelpCmd(root))
	root.AddCommand(newVersionCmd(info))
	return root
}

// newHelpCmd replaces cobra's default help command, which prints usage to
// stdout and exits 0 for unknown topics.
func newHelpCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long:  "Help provides help for any command in the application.",
		RunE: func(_ *cobra.Command, args []string) error {
			target, rest, err := root.Find(args)
			if err != nil || target == nil || len(rest) > 0 {
				return &helpTopicError{topic: strings.Join(args, " "), root: root.Name()}
			}
			target.InitDefaultHelpFlag()
			target.InitDefaultVersionFlag()
			return target.Help()
		},
	}
}

// helpTopicError is returned by "help <topic>" when the topic is not a
// command. Its message ends with a hint on how to list the commands.
type helpTopicError struct {
	topic string
	root  string
}

func (e *helpTopicError) Error() string {
	return fmt.Sprintf("unknown help topic %q\nRun '%s --help' for usage.", e.topic, e.root)
}

// Run executes the CLI with args and returns the process exit code. It owns
// all mapping from errors to exit codes.
func Run(info buildinfo.Info, args []string, stdout, stderr io.Writer) int {
	cmd := NewRootCmd(info, stdout, stderr)
	if args == nil {
		args = []string{}
	}
	cmd.SetArgs(args)
	err := cmd.Execute()
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsageShown):
		return 1
	default:
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	return Run(buildinfo.Get(), os.Args[1:], os.Stdout, os.Stderr)
}
