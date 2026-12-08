package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
)

func newVersionCmd(info buildinfo.Info) *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print version and build information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return writeVersion(cmd.OutOrStdout(), info, format)
		},
	}
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

func writeVersion(w io.Writer, info buildinfo.Info, format string) error {
	switch format {
	case "text":
		_, err := io.WriteString(w, versionLine(info))
		return err
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(info)
	default:
		return fmt.Errorf("unsupported format %q (want text or json)", format)
	}
}

// versionLine renders the text form of the version, with a trailing newline.
// It is shared by "cacheblame version" and "cacheblame --version".
func versionLine(info buildinfo.Info) string {
	parts := make([]string, 0, 4)
	if info.Commit != "" {
		parts = append(parts, "commit "+info.Commit)
	}
	if info.Date != "" {
		parts = append(parts, "built "+info.Date)
	}
	parts = append(parts, info.GoVersion, info.Platform)
	return fmt.Sprintf("cacheblame %s (%s)\n", info.Version, strings.Join(parts, ", "))
}
