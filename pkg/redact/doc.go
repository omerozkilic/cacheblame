// Package redact keeps secrets and host details out of everything cacheblame
// prints or persists (CLAUDE.md rule 8, ADR-0019).
//
// It provides:
//   - [Masker], which masks known values such as build-arg values in free
//     text and then applies [Credentials];
//   - [Credentials], the always-on credential patterns;
//   - [Instruction], the display of an instruction with ARG, ENV and LABEL
//     values elided;
//   - [CacheRef] and [ParseCacheRef], which keep only allow-listed cache
//     attributes;
//   - [DisplayPath] and [OutsideContext], which never return absolute paths.
//
// Every output path and the fingerprint use this package; no other package
// keeps a local copy of these rules.
package redact
