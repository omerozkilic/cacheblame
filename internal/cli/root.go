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
var errUsageShown = &ExitError{Code: 1}

// NewRootCmd builds the root command. Requested output (reports, help,
// version) goes to stdout; usage for invalid invocations and errors go to
// stderr.
func NewRootCmd(info buildinfo.Info, stdout, stderr io.Writer) *cobra.Command {
	return newRootCmd(info, stdout, stderr, nil)
}

// newRootCmd builds the root command; d replaces the production effects of
// build when it is not nil (tests).
func newRootCmd(info buildinfo.Info, stdout, stderr io.Writer, d *deps) *cobra.Command {
	root := &cobra.Command{
		Use:           "cacheblame",
		Short:         "Explain why your Docker build cache missed",
		SilenceUsage:  true,
		SilenceErrors: true,
		// A bare invocation is not a request for help: print usage to
		// stderr and fail. Args stays unset so cobra still rejects
		// unknown commands.
		RunE: func(cmd *cobra.Command, _ []string) error {
			if v, _ := cmd.Flags().GetBool("version"); v {
				_, err := io.WriteString(cmd.OutOrStdout(), versionLine(info))
				return err
			}
			if _, err := io.WriteString(cmd.ErrOrStderr(), cmd.UsageString()); err != nil {
				return err
			}
			return errUsageShown
		},
	}
	root.PersistentFlags().String("format", "text", "output format: text, json, sarif or markdown (depends on the command)")
	root.SetOut(stdout)
	root.SetErr(stderr)
	// --version is a plain flag rather than cobra's Version field: a custom
	// version template makes cobra execute text/template, which disables the
	// linker's dead-code elimination of methods (about 1.5 MB).
	root.Flags().BoolP("version", "v", false, "version for cacheblame")
	root.SetHelpCommand(newHelpCmd(root))
	root.AddCommand(newLintCmd(info), newVersionCmd(info), newBuildCmd(info, d))
	root.AddCommand(newExplainCmd(info, d))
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
	return runRoot(NewRootCmd(info, stdout, stderr), args, stderr)
}

// runWithDeps is Run with injected effects.
func runWithDeps(info buildinfo.Info, args []string, stdout, stderr io.Writer, d *deps) int {
	return runRoot(newRootCmd(info, stdout, stderr, d), args, stderr)
}

// runRoot executes root with args and maps the result to an exit code: an
// *ExitError yields its Code (printing its message only when it has one),
// any other error yields 1.
func runRoot(root *cobra.Command, args []string, stderr io.Writer) int {
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		return 0
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		if exitErr.Err != nil {
			_, _ = fmt.Fprintf(stderr, "Error: %v\n", exitErr.Err)
		}
		return exitErr.Code
	}
	_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
	return 1
}

// formatFlag returns the value of the persistent --format flag.
func formatFlag(cmd *cobra.Command) string {
	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return ""
	}
	return format
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	return Run(buildinfo.Get(), os.Args[1:], os.Stdout, os.Stderr)
}
