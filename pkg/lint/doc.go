// Package lint runs cacheblame's static rules on a Dockerfile and its build
// context, without build history, and produces a report (pkg/report).
//
// Run fills the Input's derived fields (context candidates and readability),
// adds notices for custom frontends, parser warnings and unreadable contexts,
// then runs every registered rule in order and finalizes the report.
//
// Privacy (D8): rules never put ARG or ENV values, including Dockerfile
// defaults, into summaries, evidence or fixes. ARG and ENV instructions are
// never rendered from their original text.
package lint
