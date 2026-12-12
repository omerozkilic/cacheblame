package cli

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
)

// storeEnv overrides the default store location (design §4.3); --store
// wins over it.
const storeEnv = "CACHEBLAME_STORE"

// redactModes are the values of --redact.
var redactModes = []string{"auto", "on", "off"}

// ownBuildFlags are cacheblame's own flags of build, with whether they take
// a value. They are recognised only before the first other argument (D21).
var ownBuildFlags = map[string]bool{
	"--format":           true,
	"--fail-on":          true,
	"--price-per-minute": true,
	"--currency":         true,
	"--redact":           true,
	"--store":            true,
	"--no-hash-cache":    false,
	"--help":             false,
	"-h":                 false,
}

// splitBuildArgs splits the arguments of build into cacheblame's own flags
// and the arguments passed to `docker buildx build`. Own flags are
// recognised only at the start; the first other argument and everything
// after it belong to buildx. "--" ends the own flags and is dropped.
func splitBuildArgs(args []string) (own, buildxArgs []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return own, nonNil(args[i+1:]), nil
		}
		name, _, hasValue := strings.Cut(a, "=")
		takesValue, ok := ownBuildFlags[name]
		if !ok {
			return own, nonNil(args[i:]), nil
		}
		own = append(own, a)
		if takesValue && !hasValue {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("flag needs an argument: %s", name)
			}
			i++
			own = append(own, args[i])
		}
	}
	return own, nil, nil
}

func nonNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// sharedFlags are the flags build and explain share for output redaction,
// the record store and the hash cache.
type sharedFlags struct {
	redact      string
	store       string
	noHashCache bool
	failOn      []string
	price       string
	currency    string
}

// addStoreFlags registers --redact, --store, --no-hash-cache and --fail-on
// on cmd.
func addStoreFlags(cmd *cobra.Command, o *sharedFlags) {
	f := cmd.Flags()
	f.StringVar(&o.redact, "redact", "auto",
		"mask build-arg values in progress on stderr: auto (on in CI or when stderr is not a terminal), on or off")
	f.StringVar(&o.store, "store", "",
		"where build records are kept: a directory, file://PATH or none (default the state directory; env "+storeEnv+")")
	f.BoolVar(&o.noHashCache, "no-hash-cache", false, "hash every file of the build context instead of reusing cached hashes")
	f.StringVar(&o.price, "price-per-minute", "",
		"runner price per minute, to show what the re-run steps cost (an upper bound, like the time)")
	f.StringVar(&o.currency, "currency", "USD", "label for --price-per-minute (nothing is converted)")
	f.StringArrayVar(&o.failOn, "fail-on", nil,
		"exit 2 when a finding or cause matches: never, any, unknown, severity:<note|warning|error>, code:CBnnn, miss-before-step:N (repeatable, comma-separated; default never)")
}

// checkRedact validates a --redact value.
func checkRedact(flag string) error {
	for _, m := range redactModes {
		if flag == m {
			return nil
		}
	}
	return fmt.Errorf("invalid value %q for --redact (want %s)", flag, joinOr(redactModes))
}

// redactMode reports whether progress on stderr is redacted: --redact on,
// or auto when CI is set or stderr is not a terminal (design §7.3).
func redactMode(flag string, getenv func(string) string, isTTY bool) bool {
	switch flag {
	case "on":
		return true
	case "off":
		return false
	}
	return getenv("CI") != "" || !isTTY
}

// storeLocation resolves --store, else CACHEBLAME_STORE. A local path is
// made absolute; an empty Path means the default state directory.
func storeLocation(flag string, getenv func(string) string) (store.Location, error) {
	v := flag
	if v == "" {
		v = getenv(storeEnv)
	}
	if v == "" {
		return store.Location{Kind: store.KindLocal}, nil
	}
	loc, err := store.ParseLocation(v)
	if err != nil {
		return store.Location{}, err
	}
	if loc.Kind == store.KindLocal {
		abs, err := filepath.Abs(loc.Path)
		if err != nil {
			return store.Location{}, fmt.Errorf("store: %w", err)
		}
		loc.Path = abs
	}
	return loc, nil
}

// pricer prices the estimated loss of a report; the zero pricer does nothing.
type pricer struct {
	perMinute float64
	currency  string
	set       bool
}

// parsePricer validates --price-per-minute and --currency.
func parsePricer(o sharedFlags) (pricer, error) {
	if o.price == "" {
		return pricer{}, nil
	}
	v, err := strconv.ParseFloat(o.price, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return pricer{}, fmt.Errorf("invalid value %q for --price-per-minute (want a number of at least 0, such as 0.008)", o.price)
	}
	if strings.TrimSpace(o.currency) == "" {
		return pricer{}, errors.New("--currency must not be empty")
	}
	return pricer{perMinute: v, currency: strings.TrimSpace(o.currency), set: true}, nil
}

// apply adds the cost to the estimated loss of r, if there is one.
func (p pricer) apply(r *report.Report) {
	if p.set && r.EstimatedLoss != nil {
		r.EstimatedLoss.Price(p.perMinute, p.currency)
	}
}
