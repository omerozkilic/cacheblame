package buildx

import (
	"errors"
	"strings"
)

// BuilderInfo is what cacheblame needs from `docker buildx inspect`: the
// builder, its driver and its first node. BuildKitVersion is "" when the node
// is not running.
type BuilderInfo struct {
	Name, Driver, Node, BuildKitVersion string
}

// ParseInspect reads the text output of `docker buildx inspect [builder]`
// (commands/inspect.go in buildx v0.39.0). Endpoints, labels and errors are
// not kept.
func ParseInspect(out string) (BuilderInfo, error) {
	var info BuilderInfo
	inNodes, nodeSeen := false, false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue // blank lines, labels, GC policies, features
		}
		if line == "Nodes:" {
			inNodes = true
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch {
		case !inNodes && key == "Name":
			info.Name = value
		case !inNodes && key == "Driver":
			info.Driver = value
		case inNodes && key == "Name":
			if nodeSeen {
				return finishInspect(info)
			}
			nodeSeen = true
			info.Node = value
		case inNodes && key == "BuildKit version":
			info.BuildKitVersion = value
		}
	}
	return finishInspect(info)
}

func finishInspect(info BuilderInfo) (BuilderInfo, error) {
	if info.Name == "" {
		return BuilderInfo{}, errors.New(`no builder name in "docker buildx inspect" output`)
	}
	return info, nil
}
