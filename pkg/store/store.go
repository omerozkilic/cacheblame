package store

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// ErrNotFound is returned by ByBuildRef when no usable record has the ref.
var ErrNotFound = errors.New("store: no stored record for this build")

// Store keeps fingerprint records grouped by store key (KeyID).
type Store interface {
	// Put stores f under f.Key.ID as a new immutable record named after
	// f.ID, then prunes the store. It never replaces a record.
	Put(ctx context.Context, f *fingerprint.Fingerprint) error
	// Candidates lists the usable records of keyID that completed before
	// before, newest first (ties by id, descending). Unusable records are
	// skipped with one store-record-skipped notice.
	Candidates(ctx context.Context, keyID string, before time.Time) ([]Candidate, []report.Notice, error)
	// ByBuildRef returns the newest usable record of keyID whose build.ref
	// is ref, or ErrNotFound.
	ByBuildRef(ctx context.Context, keyID, ref string) (*fingerprint.Fingerprint, error)
	// Prune applies retention: the newest 20 records per key are kept, keys
	// idle for 90 days are removed, and so are temporary files older than
	// one hour.
	Prune(ctx context.Context) error
}

// Candidate is a usable record. Load decodes it again on demand, so that
// listing candidates does not keep every record in memory.
type Candidate struct {
	ID          string
	CompletedAt time.Time
	Load        func() (*fingerprint.Fingerprint, error)
}

// Options configure a local store.
type Options struct {
	// Now is the clock for retention; nil means time.Now.
	Now func() time.Time
	// Rand names temporary files; nil means crypto/rand.
	Rand io.Reader
	// KeyID is the digest-key id of this run (fingerprint.Keyer.ID, empty
	// without a key). Records with another digest-key id are not
	// comparable and are skipped.
	KeyID string
}
