// Package codes is the registry of cacheblame's stable codes (CBnnn).
//
// Every code has an identifier, a SARIF rule name, a title, a family, a
// default severity, short and full descriptions, fix guidance, the fix kinds
// its findings may carry, whether lint emits it, and one documentation page
// under docs/codes/.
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
	Family          string   // "build-context" (CB0xx), "dockerfile" (CB1xx), "lint" (CB5xx) or "unknown" (CB900)
	DefaultSeverity string   // "error" | "warning" | "note"
	Short           string   // one sentence
	Full            string   // one paragraph
	FixGuidance     string   // one paragraph, used for SARIF help
	FixKinds        []string // fix kinds findings of this code may carry
	Static          bool     // emitted by lint; only static codes are SARIF rules
}

// DocsURL returns the URL of the code's documentation page.
func (c Code) DocsURL() string {
	return DocsBase + c.ID + ".md"
}

// registry holds the codes sorted by ID. Only codes that cacheblame
// implements are registered.
var registry = []Code{
	{
		ID:              "CB001",
		Name:            "FileContentChanged",
		Title:           "File content changed",
		Family:          "build-context",
		DefaultSeverity: "note",
		Short:           "A COPY or ADD from the build context missed the cache because the content of a file it copies changed.",
		Full: "A COPY or ADD from the build context missed the cache because at least one file it copies exists in both " +
			"the build and its baseline with different content. BuildKit keys the step on the content of every copied " +
			"file, so the step and every later step of the stage run again. Under a COPY of the whole context, edits to " +
			"the Dockerfile and the ignore file count as such changes. Files read through RUN --mount=type=bind are not " +
			"compared.",
		FixGuidance: "A content change is usually intended. If the step does not need the changed files, copy a " +
			"narrower set of paths (for example the dependency manifests before the install step) or exclude the files " +
			"in the ignore file.",
	},
	{
		ID:              "CB002",
		Name:            "FileMetadataChanged",
		Title:           "File metadata changed",
		Family:          "build-context",
		DefaultSeverity: "warning",
		Short:           "A COPY or ADD from the build context missed the cache because the mode of a file it copies changed while its content did not.",
		Full: "A COPY or ADD from the build context missed the cache because the mode bits of at least one copied file " +
			"differ from the baseline while its content is equal. BuildKit keys the step on file modes as well as " +
			"content, and COPY --chmod does not remove the source mode from the key. Typical sources are chmod in a " +
			"script, core.fileMode, a different umask or extracted archives. Directory-mode and extended-attribute " +
			"changes, and contexts on Windows, are reported with possible confidence.",
		FixGuidance: "Make modes deterministic at the source: commit the intended executable bit with git " +
			"update-index --chmod, align core.fileMode and the umask of the tools that write the files, or restore modes " +
			"before building. COPY --chmod does not help. The fix is manual.",
		FixKinds: []string{"manual"},
	},
	{
		ID:              "CB003",
		Name:            "FileAddedOrRemoved",
		Title:           "File added or removed",
		Family:          "build-context",
		DefaultSeverity: "note",
		Short:           "A COPY or ADD from the build context missed the cache because a file it copies was added or removed.",
		Full: "A COPY or ADD from the build context missed the cache because the set of files it copies differs from " +
			"the baseline: at least one path exists in only one of the two builds. This includes empty directories, " +
			"renames and the effect of ignore-file edits. Build outputs, logs and temporary files that land in a copied " +
			"directory are typical unintended sources.",
		FixGuidance: "If the added files are not needed in the image, exclude them in the ignore file or copy a " +
			"narrower set of paths.",
	},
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
		Static:   true,
	},
	{
		ID:              "CB100",
		Name:            "InstructionChanged",
		Title:           "Instruction changed",
		Family:          "dockerfile",
		DefaultSeverity: "note",
		Short:           "A step missed the cache because a Dockerfile instruction it depends on changed.",
		Full: "A step missed the cache because an instruction of its stage up to and including the step differs from " +
			"the baseline: the step's own text or flags changed, an earlier ARG default or ENV value changed, or an " +
			"instruction was inserted or removed before it. Comments and whitespace between instructions do not count. " +
			"Values are compared by keyed digest and never shown. Build-argument values passed on the command line are " +
			"a different input and are not reported as CB100.",
		FixGuidance: "The change was made in the Dockerfile and is usually intended. If a frequently changing value is " +
			"set early in a stage, move the ARG or ENV as close as possible to the step that needs it.",
	},
	{
		ID:              "CB101",
		Name:            "UpstreamStageChanged",
		Title:           "Upstream stage changed",
		Family:          "dockerfile",
		DefaultSeverity: "note",
		Short:           "A step that copies or mounts files from another stage missed the cache because that stage produced different files.",
		Full: "A COPY --from or RUN --mount=from step missed the cache, its own inputs are unchanged, and the stage it " +
			"reads from had a miss. BuildKit keys such steps on the content of the files they take, so the upstream " +
			"stage produced different files. A stage built FROM another stage is reported as a consequence, not as " +
			"CB101.",
		FixGuidance: "Fix the causes of the upstream stage's miss. To limit propagation, copy only the files the stage " +
			"needs from the upstream stage, and make the upstream build reproducible.",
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
		Static:   true,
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
		Static:   true,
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
		Static:   true,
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
		Static:   true,
	},
	{
		ID:              "CB900",
		Name:            "CauseNotDetermined",
		Title:           "Cause not determined",
		Family:          "unknown",
		DefaultSeverity: "warning",
		Short:           "A step missed the cache and cacheblame could not determine why.",
		Full: "A step missed the cache, but either every input cacheblame records is equal to the baseline (reason " +
			"no-input-change, typically a pruned cache or a recreated builder), or the only inputs that differ are not " +
			"explained yet (reason unmodelled-input: build-argument values, base image digests or named contexts). " +
			"The fail-on term unknown matches this code.",
		FixGuidance: "For no-input-change, check whether the builder's cache was pruned, the builder was recreated or " +
			"the previous build used another builder. For unmodelled-input, review the inputs the evidence names.",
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

// Static returns the codes that lint can emit, sorted by ID. Only these are
// SARIF rules. The result is a copy.
func Static() []Code {
	var out []Code
	for _, c := range registry {
		if c.Static {
			out = append(out, clone(c))
		}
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
