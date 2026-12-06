// Command cacheblame explains why a Docker build cache missed.
package main

import (
	"os"

	"github.com/omerozkilic/cacheblame/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
