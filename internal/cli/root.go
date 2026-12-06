// Package cli wires the cacheblame command-line interface. Command logic lives
// in plain functions; cobra only parses arguments and routes output.
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
)

// NewRootCmd builds the root command. Machine-readable output goes to stdout;
// usage and errors go to stderr.
func NewRootCmd(info buildinfo.Info, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "cacheblame",
		Short:         "Explain why your Docker build cache missed",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.AddCommand(newVersionCmd(info))
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	cmd := NewRootCmd(buildinfo.Get(), os.Stdout, os.Stderr)
	if err := cmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}
