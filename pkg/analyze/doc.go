// Package analyze explains a build's cache misses (design §5): it compares
// the current fingerprint with the baseline's step by step, finds the miss
// roots' causes, their consequences and the time they cost, and assembles
// the report.
package analyze
