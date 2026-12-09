package buildcontext

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// readXattrs returns the extended attributes of the file or directory at
// name; it may drop attributes keepXattr rejects. It is nil where the platform offers no way to read them
// (set by scan_linux.go).
var readXattrs func(name string) (map[string][]byte, error)

// Scan walks the build context at root in parallel, applies opt.Ignore and
// hashes every regular file with SHA-256. Ignored directories are not walked
// unless the ignore rules re-include paths with "!", in which case the
// parents of re-included paths are kept. Symlinks are recorded, never
// followed. The returned table is sorted by path and starts with the root.
func Scan(ctx context.Context, root string, opt ScanOptions) (*Table, Stats, error) {
	workers := opt.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	goos := opt.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}

	tbl := &Table{
		ModesReliable:  goos != "windows",
		XattrsRecorded: goos == "linux" && readXattrs != nil,
		ScanStart:      now(),
	}

	fi, err := os.Stat(root)
	if err != nil {
		return nil, Stats{}, err
	}
	if !fi.IsDir() {
		return nil, Stats{}, fmt.Errorf("%s: not a directory", filepath.Base(root))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &walker{
		ctx:      ctx,
		cancel:   cancel,
		root:     root,
		ignore:   opt.Ignore,
		descend:  opt.Ignore.hasExclusions(),
		xattrs:   tbl.XattrsRecorded,
		sem:      make(chan struct{}, workers),
		excluded: map[string]Entry{},
	}
	rootEntry := Entry{Path: "", Type: TypeDir, ModTime: fi.ModTime(), stat: sysStat(fi)}
	w.wg.Add(1)
	go w.visit("")
	w.wg.Wait()
	if err := w.firstErr(); err != nil {
		return nil, Stats{}, err
	}

	entries := append(w.entries, rootEntry)
	entries = append(entries, w.keptParents()...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })

	hc := opt.Cache
	if hc != nil {
		if goos == "windows" {
			// Windows reports neither inodes nor ctime.
			for i := range entries {
				entries[i].stat.inode, entries[i].stat.ctime = 0, 0
			}
		}
		if !inodesKnown(entries) {
			hc = nil
		}
	}
	racyAfter := tbl.ScanStart.Add(-racyWindow).UnixNano()
	st, err := hashEntries(ctx, root, entries, workers, hc, racyAfter)
	if err != nil {
		return nil, Stats{}, err
	}
	st.CacheBypassed = opt.Cache != nil && hc == nil
	for _, e := range entries {
		switch {
		case e.Path == "":
		case e.Type == TypeFile:
			st.Files++
		case e.Type == TypeDir:
			st.Dirs++
		}
	}
	tbl.Entries = entries
	return tbl, st, nil
}

type walker struct {
	ctx     context.Context
	cancel  context.CancelFunc
	root    string
	ignore  *Ignore
	descend bool // walk excluded directories: "!" patterns may re-include below
	xattrs  bool
	sem     chan struct{}
	wg      sync.WaitGroup

	mu       sync.Mutex
	entries  []Entry
	excluded map[string]Entry // excluded directories walked for re-includes
	err      error
}

func (w *walker) fail(err error) {
	w.mu.Lock()
	if w.err == nil {
		w.err = err
	}
	w.mu.Unlock()
	w.cancel()
}

func (w *walker) firstErr() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	return w.ctx.Err()
}

// visit reads the directory rel (slash-separated) and schedules its
// subdirectories.
func (w *walker) visit(rel string) {
	defer w.wg.Done()
	select {
	case w.sem <- struct{}{}:
	case <-w.ctx.Done():
		return
	}
	local, excl, subdirs, err := w.readDir(rel)
	<-w.sem
	if err != nil {
		w.fail(err)
		return
	}
	w.mu.Lock()
	w.entries = append(w.entries, local...)
	for _, e := range excl {
		w.excluded[e.Path] = e
	}
	w.mu.Unlock()
	for _, s := range subdirs {
		w.wg.Add(1)
		go w.visit(s)
	}
}

func (w *walker) readDir(rel string) (local, excl []Entry, subdirs []string, err error) {
	if err := w.ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	dir := filepath.Join(w.root, filepath.FromSlash(rel))
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, de := range des {
		p := path.Join(rel, de.Name())
		excluded, err := w.ignore.Excluded(p)
		if err != nil {
			return nil, nil, nil, err
		}
		if excluded && (!de.IsDir() || !w.descend) {
			continue
		}
		full := filepath.Join(dir, de.Name())
		fi, err := os.Lstat(full)
		if err != nil {
			return nil, nil, nil, err
		}
		e, err := w.entry(p, full, fi)
		if err != nil {
			return nil, nil, nil, err
		}
		if e.Type == TypeDir {
			subdirs = append(subdirs, p)
		}
		if excluded {
			excl = append(excl, e)
			continue
		}
		local = append(local, e)
	}
	return local, excl, subdirs, nil
}

func (w *walker) entry(p, full string, fi fs.FileInfo) (Entry, error) {
	m := fi.Mode()
	e := Entry{Path: p, ModTime: fi.ModTime(), stat: sysStat(fi)}
	switch {
	case m.IsRegular():
		e.Type = TypeFile
		e.Size = fi.Size()
		e.Mode = mode12(m)
	case m.IsDir():
		e.Type = TypeDir
		e.Mode = mode12(m)
	case m&fs.ModeSymlink != 0:
		e.Type = TypeSymlink
		link, err := os.Readlink(full)
		if err != nil {
			return e, err
		}
		e.Link = link
		return e, nil // xattrs of a link would be read from its target
	default:
		e.Type = TypeOther
		e.Mode = mode12(m)
	}
	if w.xattrs {
		attrs, err := readXattrs(full)
		if err != nil {
			return e, err
		}
		kept := map[string][]byte{}
		for name, v := range attrs {
			if keepXattr(name) {
				kept[name] = v
			}
		}
		if len(kept) > 0 {
			e.Xattrs = xattrDigest(kept)
			e.HasXattrs = true
		}
	}
	return e, nil
}

// keptParents returns the excluded directories that are parents of an
// included entry; the build context contains them.
func (w *walker) keptParents() []Entry {
	if len(w.excluded) == 0 {
		return nil
	}
	need := map[string]bool{}
	for _, e := range w.entries {
		for p := e.Path; ; {
			i := strings.LastIndexByte(p, '/')
			if i < 0 {
				break
			}
			p = p[:i]
			if need[p] {
				break
			}
			need[p] = true
		}
	}
	var out []Entry
	for p, e := range w.excluded {
		if need[p] {
			out = append(out, e)
		}
	}
	return out
}

// inodesKnown reports whether every regular file has an inode; without
// inodes (Windows, some network file systems) a stat key cannot tell a
// replaced file from the original, so the hash cache is bypassed.
func inodesKnown(entries []Entry) bool {
	for _, e := range entries {
		if e.Type == TypeFile && e.stat.inode == 0 {
			return false
		}
	}
	return true
}

// hashEntries fills Content for every regular file using workers goroutines,
// consulting hc when it is not nil. Files changed at or after racyAfter (unix
// ns) are never answered from or stored in hc.
func hashEntries(ctx context.Context, root string, entries []Entry, workers int, hc *HashCache, racyAfter int64) (Stats, error) {
	var st Stats
	if hc != nil {
		hc.begin()
	}
	jobs := make(chan int)
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var hashed, hits int
			var bytes int64
			for i := range jobs {
				e := &entries[i]
				full := filepath.Join(root, filepath.FromSlash(e.Path))
				var hit bool
				var n int64
				var err error
				if hc != nil {
					hit, n, err = hc.hashEntry(full, e, racyAfter)
				} else {
					e.Content, n, err = hashFile(full)
				}
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				if hit {
					hits++
					continue
				}
				hashed++
				bytes += n
			}
			mu.Lock()
			st.Hashed += hashed
			st.CacheHits += hits
			st.Bytes += bytes
			mu.Unlock()
		}()
	}
	var ctxErr error
feed:
	for i := range entries {
		if entries[i].Type != TypeFile {
			continue
		}
		select {
		case jobs <- i:
		case <-ctx.Done():
			ctxErr = ctx.Err()
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return Stats{}, firstErr
	}
	if ctxErr != nil {
		return Stats{}, ctxErr
	}
	return st, nil
}

// mode12 returns the permission bits plus setuid, setgid and sticky.
func mode12(m fs.FileMode) uint16 {
	v := uint16(m.Perm()) //nolint:gosec // Perm is at most 0o777
	if m&fs.ModeSetuid != 0 {
		v |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		v |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		v |= 0o1000
	}
	return v
}

// keepXattr reports whether an extended attribute takes part in BuildKit's
// checksum: security.capability does, other security.*, trusted.*, system.*
// and com.apple.* do not.
func keepXattr(name string) bool {
	if name == "security.capability" {
		return true
	}
	for _, prefix := range []string{"security.", "trusted.", "system.", "com.apple."} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// xattrDigest is the SHA-256 over the attributes sorted by name, each framed
// as name, NUL, 8-byte big-endian value length, value.
func xattrDigest(attrs map[string][]byte) [32]byte {
	names := make([]string, 0, len(attrs))
	for n := range attrs {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	var n [8]byte
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		binary.BigEndian.PutUint64(n[:], uint64(len(attrs[name])))
		h.Write(n[:])
		h.Write(attrs[name])
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}
