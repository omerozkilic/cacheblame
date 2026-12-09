package buildx

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is a buildx release version.
type Version struct {
	Major, Minor, Patch int
	Raw                 string // as printed, e.g. "v0.39.0-desktop.1"; "" for constants
}

// Minimum buildx versions (design D5): --progress=rawjson and buildx.build.ref
// for build, `history inspect --format json` for explain.
var (
	MinBuild   = Version{Major: 0, Minor: 13, Patch: 0}
	MinExplain = Version{Major: 0, Minor: 21, Patch: 0}
)

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)

// ParseVersion reads the output of `docker buildx version`, such as
// "github.com/docker/buildx v0.39.0 360040a…". Pre-release and build suffixes
// ("-desktop.1", "-rc1") are kept in Raw and ignored for comparisons.
func ParseVersion(out string) (Version, error) {
	for _, field := range strings.Fields(out) {
		m := versionRE.FindStringSubmatch(field)
		if m == nil {
			continue
		}
		var nums [3]int
		ok := true
		for i := range nums {
			n, err := strconv.Atoi(m[i+1])
			if err != nil {
				ok = false
				break
			}
			nums[i] = n
		}
		if ok {
			return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Raw: field}, nil
		}
	}
	return Version{}, errors.New(`no version found in "docker buildx version" output`)
}

// AtLeast reports whether v is minimum or newer, comparing major, minor and patch.
func (v Version) AtLeast(minimum Version) bool {
	if v.Major != minimum.Major {
		return v.Major > minimum.Major
	}
	if v.Minor != minimum.Minor {
		return v.Minor > minimum.Minor
	}
	return v.Patch >= minimum.Patch
}

// String returns Raw, or "vMAJOR.MINOR.PATCH" when Raw is empty.
func (v Version) String() string {
	if v.Raw != "" {
		return v.Raw
	}
	return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
}
