package lint

import (
	"regexp"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/shell"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// install is a dependency-install command found in a RUN instruction.
type install struct {
	Ecosystem string // "npm", "yarn", "pip", ...
	Command   string // the command's words joined with spaces
}

// segmentSep separates the commands of a RUN: "&&", "||", ";", "|" and
// newlines. "||" is listed before "|" so that it matches first.
var segmentSep = regexp.MustCompile(`&&|\|\||;|\||\n`)

// assignment matches a leading NAME=value word of a command.
var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// findInstall returns the first dependency-install command of run (D11) and
// the number of commands in it. The command text and the heredoc bodies are
// split into commands on "&&", "||", ";", "|" and newlines; each command is
// split into words with an empty environment, so variable values never
// reach the result, and leading NAME=value words are skipped.
func findInstall(run *dockerfile.Run, escape rune) (inst install, segments int, ok bool) {
	lex := shell.NewLex(escape)
	env := shell.EnvsFromSlice(nil)
	texts := append([]string{run.Command}, run.Heredocs...)
	for i, text := range texts {
		if i > 0 {
			text = strings.ReplaceAll(text, "\\\n", " ")
		}
		for _, seg := range segmentSep.Split(text, -1) {
			words := commandWords(lex, env, seg)
			if len(words) == 0 || heredocMarkers(words) || strings.HasPrefix(words[0], "#") {
				continue
			}
			segments++
			if ok {
				continue
			}
			if eco, matched := matchInstall(words); matched {
				inst, ok = install{Ecosystem: eco, Command: strings.Join(words, " ")}, true
			}
		}
	}
	return inst, segments, ok
}

// commandWords splits seg into words, falling back to whitespace splitting
// when the shell lexer rejects it, and drops leading assignments.
func commandWords(lex *shell.Lex, env shell.EnvGetter, seg string) []string {
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return nil
	}
	words, err := lex.ProcessWords(seg, env)
	if err != nil {
		words = strings.Fields(seg)
	}
	for len(words) > 0 && assignment.MatchString(words[0]) {
		words = words[1:]
	}
	return words
}

// heredocMarkers reports whether every word is a heredoc marker such as
// "<<EOF": the command of a RUN whose script is a heredoc.
func heredocMarkers(words []string) bool {
	for _, w := range words {
		if !strings.HasPrefix(w, "<<") {
			return false
		}
	}
	return true
}

// matchInstall reports the ecosystem of words when they are an install
// command of the allow-list.
func matchInstall(w []string) (string, bool) {
	sub := func(i int) string {
		if i < len(w) {
			return w[i]
		}
		return ""
	}
	switch w[0] {
	case "npm":
		switch sub(1) {
		case "ci":
			return "npm", true
		case "install", "i":
			return "npm", flagsOnly(w[2:])
		}
	case "yarn":
		if flagsOnly(w[1:]) || sub(1) == "install" {
			return "yarn", true
		}
	case "pnpm":
		if sub(1) == "install" || sub(1) == "i" {
			return "pnpm", flagsOnly(w[2:])
		}
	case "pip", "pip3":
		if sub(1) == "install" {
			return "pip", requirementsFile(w[2:]) != ""
		}
	case "python", "python3":
		if sub(1) == "-m" && sub(2) == "pip" && sub(3) == "install" {
			return "pip", requirementsFile(w[4:]) != ""
		}
	case "poetry":
		return "poetry", sub(1) == "install"
	case "uv":
		return "uv", sub(1) == "sync"
	case "pipenv":
		if sub(1) == "install" {
			return "pipenv", flagsOnly(w[2:])
		}
	case "go":
		return "go", sub(1) == "mod" && sub(2) == "download"
	case "bundle":
		return "bundler", sub(1) == "install"
	case "composer":
		return "composer", sub(1) == "install"
	case "cargo":
		return "cargo", sub(1) == "fetch"
	case "mvn", "./mvnw":
		return "maven", containsWord(w[1:], "dependency:go-offline", "dependency:resolve")
	case "gradle", "./gradlew":
		return "gradle", containsWord(w[1:], "dependencies")
	case "dotnet":
		return "dotnet", sub(1) == "restore"
	case "mix":
		return "mix", sub(1) == "deps.get"
	}
	return "", false
}

// flagsOnly reports whether every word is a flag (starts with "-").
func flagsOnly(words []string) bool {
	for _, w := range words {
		if !strings.HasPrefix(w, "-") {
			return false
		}
	}
	return true
}

func containsWord(words []string, want ...string) bool {
	for _, w := range words {
		for _, x := range want {
			if w == x {
				return true
			}
		}
	}
	return false
}

// requirementsFile returns the file of the first -r or --requirement option
// in the arguments of "pip install", or "".
func requirementsFile(args []string) string {
	for i, a := range args {
		switch {
		case a == "-r" || a == "--requirement":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case strings.HasPrefix(a, "--requirement="):
			return strings.TrimPrefix(a, "--requirement=")
		case strings.HasPrefix(a, "-r") && len(a) > 2:
			return a[2:]
		}
	}
	return ""
}
