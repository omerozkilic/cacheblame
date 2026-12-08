// Package codes is the registry of cacheblame's stable codes (CBnnn).
//
// Every code has an identifier, a SARIF rule name, a title, a family, a
// default severity, short and full descriptions, fix guidance, the fix kinds
// its findings may carry, and one documentation page under docs/codes/.
// Codes are part of the public report contract (ADR-0007, ADR-0013): they are
// never renamed or removed within a schema version.
package codes

import (
	"cmp"
	"slices"
)

// DocsBase is the URL prefix of the code documentation pages.
const DocsBase = "https://github.com/omerozkilic/cacheblame/blob/main/docs/codes/"

// Code describes one registered code.
type Code struct {
	ID              string   // "CB500"
	Name            string   // SARIF rule name, PascalCase
	Title           string   // human title, also the report's finding title
	Family          string   // "build-context" (CB0xx) or "lint" (CB5xx)
	DefaultSeverity string   // "error" | "warning" | "note"
	Short           string   // one sentence
	Full            string   // one paragraph
	FixGuidance     string   // one paragraph, used for SARIF help
	FixKinds        []string // fix kinds findings of this code may carry
}

// DocsURL returns the URL of the code's documentation page.
func (c Code) DocsURL() string {
	return DocsBase + c.ID + ".md"
}

// registry holds the codes sorted by ID. Only codes that cacheblame
// implements are registered.
var registry = []Code{
	{
		ID:              "CB010",
		Name:            "LikelyIgnorablePathInContext",
		Title:           "Likely-ignorable path in the build context",
		Family:          "build-context",
		DefaultSeverity: "warning",
		Short:           "A path that images rarely need, such as a VCS, dependency, cache or editor directory, is copied from the build context.",
		Full: "The build context contains a path that images rarely need, such as .git, node_modules, coverage reports, " +
			"tool caches or editor and agent directories, the ignore file does not exclude it, and a broad COPY or ADD " +
			"(for example COPY . .) includes it. These paths change often and independently of the application, so " +
			"every change to them invalidates the cache of that COPY and of every later step in the stage. VCS and " +
			"dependency directories are reported as warnings, other candidates as notes.",
		FixGuidance: "Add the path to the ignore file that applies to the Dockerfile. The dockerignore-append fix " +
			"appends the exact path, relative to the context, and is safe to apply. If the image really needs the " +
			"path, copy it explicitly instead of relying on a broad COPY.",
		FixKinds: []string{"dockerignore-append"},
	},
	{
		ID:              "CB500",
		Name:            "WholeContextCopyBeforeDependencyInstall",
		Title:           "Whole build context copied before dependency install",
		Family:          "lint",
		DefaultSeverity: "warning",
		Short:           "A COPY or ADD of the whole build context comes before a dependency install command in the same stage.",
		Full: "Within one stage, a COPY or ADD of the whole build context (or of the directory that holds the dependency " +
			"manifests) precedes a RUN that installs dependencies, such as npm ci, pip install -r, go mod download or " +
			"bundle install, and the ecosystem's manifests were not copied on their own first. Any change to any source " +
			"file then invalidates the install step, so dependencies are downloaded and installed again on every change.",
		FixGuidance: "Copy only the dependency manifests (for example package.json and package-lock.json), run the " +
			"install, and copy the rest of the context afterwards. The reorder-copy fix does this but is not marked " +
			"safe: install scripts may need source files, and workspaces or monorepos may need more manifests. When the " +
			"RUN mixes the install with commands that need the sources, the fix is manual.",
		FixKinds: []string{"reorder-copy", "manual"},
	},
	{
		ID:              "CB501",
		Name:            "MissingDockerignore",
		Title:           "Missing .dockerignore",
		Family:          "lint",
		DefaultSeverity: "warning",
		Short:           "The Dockerfile copies the whole build context but no .dockerignore file applies to it.",
		Full: "No ignore file exists where BuildKit looks for one (<Dockerfile>.dockerignore next to the Dockerfile, " +
			"then .dockerignore at the context root), and at least one COPY or ADD copies the whole build context. " +
			"Everything in the context, including VCS metadata, dependency directories and local caches, is then sent " +
			"to the builder and checksummed, and any change to it invalidates the cache of that COPY and all later " +
			"steps. The finding is a warning when likely-ignorable paths were found in the context and a note otherwise.",
		FixGuidance: "Create a .dockerignore at the context root that excludes paths the image does not need. The " +
			"dockerignore-append fix creates the file with the likely-ignorable paths found in the context (or .git when " +
			"the context could not be listed) and is safe to apply; review it and add project-specific paths.",
		FixKinds: []string{"dockerignore-append", "manual"},
	},
	{
		ID:              "CB502",
		Name:            "UnpinnedBaseImage",
		Title:           "Unpinned base image",
		Family:          "lint",
		DefaultSeverity: "warning",
		Short:           "A base image or COPY --from image is referenced without a digest.",
		Full: "A FROM instruction, or a COPY --from that names a registry image, refers to the image without an " +
			"@sha256: digest. The same tag can point to a new digest at any time, and every step in the stage misses " +
			"the cache on a builder that resolves the new digest. A missing tag or latest is reported as a warning, " +
			"any other tag without a digest as a note.",
		FixGuidance: "Pin the image to a digest in the form image:tag@sha256:<digest>. Look the digest up with " +
			"docker buildx imagetools inspect <image:tag> --format '{{json .Manifest.Digest}}'. The pin-base-image fix " +
			"carries no edits because lint works offline; update pinned digests deliberately, for example with a " +
			"dependency update bot.",
		FixKinds: []string{"pin-base-image"},
	},
	{
		ID:              "CB503",
		Name:            "VolatileArgDeclaredEarly",
		Title:           "Volatile ARG declared early",
		Family:          "lint",
		DefaultSeverity: "warning",
		Short:           "An ARG whose value usually changes on every build is declared before RUN steps that do not use it.",
		Full: "A build argument from a fixed list of names that usually change on every build (commit hashes, build " +
			"dates, build numbers, CI run identifiers and cache busters such as GIT_COMMIT or BUILD_DATE) is declared " +
			"inside a stage, and RUN steps follow the declaration before the first instruction that references it. " +
			"Build arguments in scope are part of the cache key of every later RUN, so those steps run again whenever " +
			"the value changes, even though they do not use it.",
		FixGuidance: "Declare the ARG immediately before the first instruction that uses it, or as late as possible " +
			"when it is not referenced. The move-arg-later fix moves the declaration but is not marked safe, because a " +
			"RUN can read the argument implicitly as an environment variable. When the ARG has a default value or " +
			"declares several names, the fix is manual so that no value is ever printed.",
		FixKinds: []string{"move-arg-later", "manual"},
	},
}

// All returns every registered code, sorted by ID. The result is a copy;
// changing it does not change the registry.
func All() []Code {
	out := make([]Code, len(registry))
	for i, c := range registry {
		out[i] = clone(c)
	}
	return out
}

// Lookup returns the registered code with the given ID.
func Lookup(id string) (Code, bool) {
	i, ok := slices.BinarySearchFunc(registry, id, func(c Code, id string) int {
		return cmp.Compare(c.ID, id)
	})
	if !ok {
		return Code{}, false
	}
	return clone(registry[i]), true
}

func clone(c Code) Code {
	c.FixKinds = slices.Clone(c.FixKinds)
	return c
}
