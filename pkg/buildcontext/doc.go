// Package buildcontext reproduces BuildKit's ignore-file semantics and inspects
// the build context.
//
// Ignore files are located in BuildKit v0.35.1's lookup order and matched with
// github.com/moby/patternmatcher, the same library BuildKit uses, so cacheblame
// never drifts from what a build actually sends (ADR-0012). Each pattern keeps
// the line it came from, so findings can point at ignore-file lines.
//
// patternmatcher types never appear in this package's exported API (D20).
// All paths are relative to the context root and slash-separated.
package buildcontext
