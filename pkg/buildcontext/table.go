package buildcontext

import "time"

// EntryType is the type of a context entry.
type EntryType uint8

// Entry types.
const (
	TypeFile EntryType = iota
	TypeDir
	TypeSymlink
	// TypeOther covers devices, FIFOs and sockets.
	TypeOther
)

// String returns the lower-case name of the type.
func (t EntryType) String() string {
	switch t {
	case TypeFile:
		return "file"
	case TypeDir:
		return "dir"
	case TypeSymlink:
		return "symlink"
	case TypeOther:
		return "other"
	}
	return "unknown"
}

// Entry is one path of the build context after ignore rules, with the
// metadata BuildKit keys on (ADR-0016). Owners and timestamps are not part of
// it: BuildKit's client zeroes uid/gid and its checksum has no times.
type Entry struct {
	// Path is slash-separated and relative to the context root; "" is the
	// root itself.
	Path string
	Type EntryType
	// Mode holds the permission bits plus setuid, setgid and sticky (12
	// bits). It is 0 for symlinks and for the context root, whose mode
	// BuildKit ignores.
	Mode uint16
	// Size is the content size of regular files; 0 otherwise.
	Size int64
	// Content is the SHA-256 of a regular file's content; zero otherwise.
	Content [32]byte
	// Link is a symlink's target as stored.
	Link string
	// Xattrs is the SHA-256 over the filtered, sorted extended attributes;
	// zero when HasXattrs is false.
	Xattrs    [32]byte
	HasXattrs bool
	// ModTime is kept in memory only (explain uses it to downgrade
	// confidence) and is never serialised.
	ModTime time.Time

	stat statKey
}

// statKey is the stat information a hash cache keys on. It never leaves
// memory.
type statKey struct {
	size   int64
	mtime  int64 // ns
	ctime  int64 // ns; 0 where unavailable
	inode  uint64
	device uint64
	mode   uint32 // fs.FileMode
}

// Table is the scanned build context.
type Table struct {
	// Entries are sorted by Path; the root ("") comes first.
	Entries []Entry
	// ModesReliable is false where the operating system has no Unix
	// permission bits (Windows); modes are then recorded as Go reports them.
	ModesReliable bool
	// XattrsRecorded is false where extended attributes cannot be read.
	XattrsRecorded bool
	// ScanStart is the time the scan began, from ScanOptions.Now.
	ScanStart time.Time
}

// ScanOptions configure Scan.
type ScanOptions struct {
	// Ignore holds the context's ignore rules; nil ignores nothing.
	Ignore *Ignore
	// Workers bounds parallel directory reads and file hashing; 0 means
	// GOMAXPROCS.
	Workers int
	// GOOS selects operating-system rules; "" means runtime.GOOS.
	GOOS string
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// Cache, when set, answers content digests of unchanged files and
	// records new ones; the caller saves it. nil hashes every file.
	Cache *HashCache
}

// Stats describe the work a scan did.
type Stats struct {
	// Files and Dirs count the regular files and directories in the table,
	// the context root excluded.
	Files, Dirs int
	// Hashed counts files whose content was read; CacheHits those taken from
	// a hash cache.
	Hashed, CacheHits int
	// Bytes is the number of content bytes hashed.
	Bytes int64
	// CacheBypassed reports that a hash cache was not used for this scan.
	CacheBypassed bool
}
