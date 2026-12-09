// Package fingerprint defines fingerprint format v1: what cacheblame records
// about a build so the next build of the same key can be compared with it
// (ADR-0018).
//
// A fingerprint is a gzip-compressed JSON document with its own schema
// version, independent of the report. It never holds a plain build-arg, env
// or label value, a vertex name, a log line or an error message: values are
// stored as keyed digests made by a Keyer (ADR-0019, design §4.2), and the
// build context is stored as a directory-grouped table with 64-bit keyed
// per-file hashes and a keyed Merkle root (ADR-0016, design §4.1).
package fingerprint
