package buildcontext

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Hash cache file format (all integers big-endian):
//
//	magic "CBHC", version uint16, algorithm length uint8, algorithm,
//	entry count uint32, then per entry: path length uint32, path,
//	size, mtime ns, ctime ns, inode, device (8 bytes each), mode uint32,
//	SHA-256 (32 bytes), last used (unix seconds, 8 bytes).
//
// A file with another magic, version or algorithm, or one that does not
// parse, is treated as empty.
const (
	hashCacheMagic     = "CBHC"
	hashCacheVersion   = 1
	hashCacheAlgorithm = "sha256"
	hashCacheEntryMin  = 4 + 5*8 + 4 + 32 + 8

	// racyWindow: a file changed this close to the scan start may change
	// again within the same timestamp granularity, so its digest is
	// neither trusted nor stored.
	racyWindow = 2 * time.Second
	// pruneAfter drops entries that have not been used for this long.
	pruneAfter = 30 * 24 * time.Hour
)

// HashCache remembers the content digests of a build context's regular
// files, keyed by their stat information, so a warm scan reads no file
// content (ADR-0016). One cache file belongs to one context directory. Pass it
// to Scan through ScanOptions.Cache and call Save afterwards.
//
// An entry is reused only when size, mtime, ctime, inode, device and mode all
// match and the file is outside the racy window (changed at least 2 s before
// the scan started). A file that changes while it is read is hashed once more
// and not cached. Scans on systems without inodes (inode 0) bypass the cache.
type HashCache struct {
	dir, file string
	now       func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry // as loaded
	next    map[string]cacheEntry // entries seen by scans; nil until a scan used the cache
	stamp   int64                 // last-used time recorded by the current scan

	// Test seams.
	afterRead func(name string)         // called after a file's content was read
	wrap      func(io.Writer) io.Writer // wraps the temporary file's writer in Save
}

type cacheEntry struct {
	key      statKey
	sum      [32]byte
	lastUsed int64 // unix seconds
}

// CacheDir returns the directory that holds hash cache files:
// <user cache dir>/cacheblame/hashcache. userCacheDir is os.UserCacheDir in
// production.
func CacheDir(userCacheDir func() (string, error)) (string, error) {
	base, err := userCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "cacheblame", "hashcache"), nil
}

// OpenHashCache loads the cache of the context whose real (symlink-free,
// absolute) path is contextRealPath from dir. The file is named after the
// SHA-256 of that path. A missing, corrupt or incompatible file yields an
// empty cache; only read errors are returned. now is the clock for
// last-used times and pruning; nil means time.Now.
func OpenHashCache(dir, contextRealPath string, now func() time.Time) (*HashCache, error) {
	if now == nil {
		now = time.Now
	}
	sum := sha256.Sum256([]byte(contextRealPath))
	c := &HashCache{
		dir:     dir,
		file:    filepath.Join(dir, hex.EncodeToString(sum[:])+".bin"),
		now:     now,
		entries: map[string]cacheEntry{},
	}
	data, err := os.ReadFile(c.file)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if entries, ok := decodeHashCache(data); ok {
		c.entries = entries
	}
	return c, nil
}

// Save writes the cache atomically (a temporary file renamed into place;
// the last writer wins). After a scan it keeps only the entries that scan
// saw; entries unused for 30 days are pruned.
func (c *HashCache) Save() (err error) {
	c.mu.Lock()
	src := c.entries
	if c.next != nil {
		src = c.next
	}
	cutoff := c.now().Add(-pruneAfter).Unix()
	paths := make([]string, 0, len(src))
	for p, e := range src {
		if e.lastUsed >= cutoff {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	kept := make(map[string]cacheEntry, len(paths))
	for _, p := range paths {
		kept[p] = src[p]
	}
	c.mu.Unlock()

	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, filepath.Base(c.file)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	var w io.Writer = tmp
	if c.wrap != nil {
		w = c.wrap(tmp)
	}
	bw := bufio.NewWriterSize(w, 256<<10)
	if err = encodeHashCache(bw, paths, kept); err != nil {
		return err
	}
	if err = bw.Flush(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.file)
}

// begin prepares the cache for a scan.
func (c *HashCache) begin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next == nil {
		c.next = make(map[string]cacheEntry, len(c.entries))
	}
	c.stamp = c.now().Unix()
}

// racy reports whether k changed at or after racyAfter (unix ns).
func racy(k statKey, racyAfter int64) bool {
	return max(k.mtime, k.ctime) >= racyAfter
}

// hashEntry fills e.Content for the regular file at full, from the cache
// when its entry is valid, otherwise by reading the file. It reports whether
// the cache answered and how many bytes were read.
func (c *HashCache) hashEntry(full string, e *Entry, racyAfter int64) (hit bool, n int64, err error) {
	if !racy(e.stat, racyAfter) {
		c.mu.Lock()
		ce, ok := c.entries[e.Path]
		if ok && ce.key == e.stat {
			ce.lastUsed = c.stamp
			c.next[e.Path] = ce
		}
		c.mu.Unlock()
		if ok && ce.key == e.stat {
			e.Content = ce.sum
			return true, 0, nil
		}
	}

	sum, n, after, err := hashFileStat(full, c.afterRead)
	if err != nil {
		return false, n, err
	}
	if after != e.stat {
		// The file changed between the walk and the end of the read: hash
		// it once more and describe what was read, but do not cache it.
		sum2, n2, after2, err := hashFileStat(full, c.afterRead)
		n += n2
		if err != nil {
			return false, n, err
		}
		e.Content, e.Size, e.ModTime, e.stat = sum2, after2.size, time.Unix(0, after2.mtime), after2
		return false, n, nil
	}
	e.Content = sum
	if !racy(after, racyAfter) {
		c.mu.Lock()
		c.next[e.Path] = cacheEntry{key: after, sum: sum, lastUsed: c.stamp}
		c.mu.Unlock()
	}
	return false, n, nil
}

// hashFileStat is hashFile followed by an fstat of the open file.
func hashFileStat(name string, afterRead func(string)) (sum [32]byte, n int64, k statKey, err error) {
	f, err := os.Open(name) //nolint:gosec // reading the build context is the purpose
	if err != nil {
		return sum, 0, k, err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	bp := copyBufs.Get().(*[]byte)
	n, err = io.CopyBuffer(h, f, *bp)
	copyBufs.Put(bp)
	if err != nil {
		return sum, n, k, err
	}
	if afterRead != nil {
		afterRead(name)
	}
	fi, err := f.Stat()
	if err != nil {
		return sum, n, k, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, n, sysStat(fi), nil
}

func encodeHashCache(w io.Writer, paths []string, entries map[string]cacheEntry) error {
	buf := make([]byte, 0, 4096)
	buf = append(buf, hashCacheMagic...)
	buf = binary.BigEndian.AppendUint16(buf, hashCacheVersion)
	buf = append(buf, byte(len(hashCacheAlgorithm)))
	buf = append(buf, hashCacheAlgorithm...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(paths))) //nolint:gosec // a context has far fewer than 2^32 files
	for _, p := range paths {
		e := entries[p]
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(p))) //nolint:gosec // path lengths are small
		buf = append(buf, p...)
		buf = binary.BigEndian.AppendUint64(buf, uint64(e.key.size))  //nolint:gosec // bit-preserving round trip
		buf = binary.BigEndian.AppendUint64(buf, uint64(e.key.mtime)) //nolint:gosec // bit-preserving round trip
		buf = binary.BigEndian.AppendUint64(buf, uint64(e.key.ctime)) //nolint:gosec // bit-preserving round trip
		buf = binary.BigEndian.AppendUint64(buf, e.key.inode)
		buf = binary.BigEndian.AppendUint64(buf, e.key.device)
		buf = binary.BigEndian.AppendUint32(buf, e.key.mode)
		buf = append(buf, e.sum[:]...)
		buf = binary.BigEndian.AppendUint64(buf, uint64(e.lastUsed)) //nolint:gosec // bit-preserving round trip
		if len(buf) >= 4096-hashCacheEntryMin {
			if _, err := w.Write(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
	}
	_, err := w.Write(buf)
	return err
}

// decodeHashCache parses a cache file; ok is false when it is not a
// complete file of this version and algorithm.
func decodeHashCache(data []byte) (entries map[string]cacheEntry, ok bool) {
	d := decoder{b: data}
	if string(d.bytes(len(hashCacheMagic))) != hashCacheMagic || d.u16() != hashCacheVersion {
		return nil, false
	}
	if algo := d.bytes(int(d.u8())); string(algo) != hashCacheAlgorithm {
		return nil, false
	}
	count := int(d.u32())
	if d.bad || count > len(d.b)/hashCacheEntryMin {
		return nil, false
	}
	entries = make(map[string]cacheEntry, count)
	for range count {
		p := string(d.bytes(int(d.u32())))
		var e cacheEntry
		e.key.size = int64(d.u64())  //nolint:gosec // bit-preserving round trip
		e.key.mtime = int64(d.u64()) //nolint:gosec // bit-preserving round trip
		e.key.ctime = int64(d.u64()) //nolint:gosec // bit-preserving round trip
		e.key.inode = d.u64()
		e.key.device = d.u64()
		e.key.mode = d.u32()
		copy(e.sum[:], d.bytes(len(e.sum)))
		e.lastUsed = int64(d.u64()) //nolint:gosec // bit-preserving round trip
		if d.bad {
			return nil, false
		}
		entries[p] = e
	}
	if d.bad || len(d.b) != 0 {
		return nil, false
	}
	return entries, true
}

// decoder reads big-endian values; once input runs short it returns zeros
// and sets bad.
type decoder struct {
	b   []byte
	bad bool
}

func (d *decoder) bytes(n int) []byte {
	if d.bad || n < 0 || n > len(d.b) {
		d.bad = true
		return nil
	}
	out := d.b[:n]
	d.b = d.b[n:]
	return out
}

func (d *decoder) u8() uint8 {
	if b := d.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

func (d *decoder) u16() uint16 {
	if b := d.bytes(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (d *decoder) u32() uint32 {
	if b := d.bytes(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (d *decoder) u64() uint64 {
	if b := d.bytes(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}
