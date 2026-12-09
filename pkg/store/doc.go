// Package store keeps fingerprint records between builds and picks the
// baseline a build is compared with (ADR-0018, design §4.3 and §4.4).
//
// The local store is a directory of immutable gzip-compressed records
// grouped by store key (real context path, real Dockerfile path, target and
// platform). Records are written to a temporary file and moved to a unique
// name, so concurrent builds never block each other and nothing is ever
// replaced. Records that cannot be used (unreadable, a newer schema version,
// another digest key) are skipped with a notice and never deleted; only
// retention removes records.
//
// Baseline selection lives in SelectBaseline, a pure function over decoded
// records; pkg/analyze consumes its Selection.
package store
