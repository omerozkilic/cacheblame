package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// Layout and retention (design §4.3).
const (
	storeKind    = "cacheblame.store"
	storeVersion = 1
	storeFile    = "store.json"
	keysDir      = "keys"
	keyInfoFile  = "key.json"
	recordsName  = "records"
	recordSuffix = ".json.gz"
	tmpPrefix    = ".tmp-"

	keepPerKey = 20
	idleKeyAge = 90 * 24 * time.Hour
	staleTmp   = time.Hour
)

var (
	// storeKeyRE matches a KeyID.
	storeKeyRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	// recordIDRE matches a record id that is safe as a file name.
	recordIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// storeMarker is the content of store.json.
type storeMarker struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
}

// keyInfo is key.json: what a key directory is for, for humans only. It
// never holds an absolute path.
type keyInfo struct {
	Dockerfile string `json:"dockerfile,omitempty"`
	Target     string `json:"target,omitempty"`
	Platform   string `json:"platform,omitempty"`
}

type local struct {
	dir   string
	now   func() time.Time
	keyID string

	randMu sync.Mutex
	rand   io.Reader
}

// OpenLocal opens the local store in dir. Nothing is created until the
// first Put. A store.json of another kind or a newer version is an error.
func OpenLocal(dir string, opt Options) (Store, error) {
	if dir == "" {
		return nil, errors.New("store: empty store directory")
	}
	data, err := os.ReadFile(filepath.Join(dir, storeFile)) //nolint:gosec // the store directory is chosen by the user
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("store: read %s: %w", storeFile, err)
	default:
		var m storeMarker
		if err := json.Unmarshal(data, &m); err != nil || m.Kind != storeKind {
			return nil, fmt.Errorf("store: the store directory holds a %s that is not a cacheblame store", storeFile)
		}
		if m.Version > storeVersion {
			return nil, fmt.Errorf("store: the store has version %d; this version of cacheblame reads %d", m.Version, storeVersion)
		}
	}
	s := &local{dir: dir, now: opt.Now, keyID: opt.KeyID, rand: opt.Rand}
	if s.now == nil {
		s.now = time.Now
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	return s, nil
}

func (s *local) keyDir(keyID string) string { return filepath.Join(s.dir, keysDir, keyID) }

func (s *local) recordsDir(keyID string) string {
	return filepath.Join(s.dir, keysDir, keyID, recordsName)
}

// Put writes f as keys/<f.Key.ID>/records/<f.ID>.json.gz: encoded to a
// temporary file, fsynced, then linked (or, without hard links, renamed)
// to a name that must not exist yet. Pruning follows; its errors are not
// Put's.
func (s *local) Put(ctx context.Context, f *fingerprint.Fingerprint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f == nil {
		return errors.New("store: put a nil fingerprint")
	}
	if !storeKeyRE.MatchString(f.Key.ID) {
		return errors.New("store: the fingerprint has no valid store key")
	}
	if !recordIDRE.MatchString(f.ID) {
		return errors.New("store: the fingerprint id is not a valid record name")
	}
	var buf bytes.Buffer
	if err := fingerprint.Encode(&buf, f); err != nil {
		return err
	}

	recs := s.recordsDir(f.Key.ID)
	if err := os.MkdirAll(recs, 0o700); err != nil {
		return fmt.Errorf("store: create the record directory: %w", err)
	}
	if err := s.writeOnce(s.dir, storeFile, mustJSON(storeMarker{Kind: storeKind, Version: storeVersion})); err != nil {
		return err
	}
	info := keyInfo{Dockerfile: f.Build.Dockerfile.Path, Target: f.Key.Target, Platform: f.Key.Platform}
	if err := s.writeOnce(s.keyDir(f.Key.ID), keyInfoFile, mustJSON(info)); err != nil {
		return err
	}

	tmp, err := s.temp(recs, buf.Bytes())
	if err != nil {
		return fmt.Errorf("store: write the record: %w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	final := filepath.Join(recs, f.ID+recordSuffix)
	if err := publish(tmp, final); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("store: record %s already exists", f.ID)
		}
		return fmt.Errorf("store: write the record: %w", err)
	}
	syncDir(recs)

	_ = s.Prune(ctx)
	return nil
}

// writeOnce creates dir/name with data unless it exists.
func (s *local) writeOnce(dir, name string, data []byte) error {
	final := filepath.Join(dir, name)
	if _, err := os.Lstat(final); err == nil {
		return nil
	}
	tmp, err := s.temp(dir, data)
	if err != nil {
		return fmt.Errorf("store: write %s: %w", name, err)
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := publish(tmp, final); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("store: write %s: %w", name, err)
	}
	return nil
}

// temp writes data to a new fsynced ".tmp-*" file (mode 0600) in dir.
func (s *local) temp(dir string, data []byte) (string, error) {
	s.randMu.Lock()
	defer s.randMu.Unlock()
	return writeTemp(dir, s.rand, data)
}

// writeTemp writes data to a new fsynced ".tmp-<random>" file (mode 0600)
// in dir and returns its path.
func writeTemp(dir string, r io.Reader, data []byte) (string, error) {
	var b [8]byte
	for range 10 {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		p := filepath.Join(dir, tmpPrefix+hex.EncodeToString(b[:]))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a path inside the store directory
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		serr := f.Sync()
		cerr := f.Close()
		if err := errors.Join(werr, serr, cerr); err != nil {
			_ = os.Remove(p)
			return "", err
		}
		return p, nil
	}
	return "", errors.New("no free temporary file name")
}

// publish gives the complete file tmp the name final, which must not
// exist. A hard link fails atomically when final exists; where links are
// unsupported, an existence check and a rename are the fallback.
func publish(tmp, final string) error {
	err := os.Link(tmp, final)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, serr := os.Lstat(final); serr == nil {
		return fs.ErrExist
	}
	return os.Rename(tmp, final)
}

// syncDir makes a new directory entry durable where the OS supports it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // a path inside the store directory
		_ = d.Sync()
		_ = d.Close()
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// skipReason says why a record is not usable.
type skipReason int

const (
	skipUnreadable skipReason = iota
	skipNewer
	skipOtherDigestKey
	skipOtherStoreKey
)

// skipped counts unusable records by reason.
type skipped [4]int

func (k skipped) total() int { return k[0] + k[1] + k[2] + k[3] }

// notices returns one store-record-skipped notice, or nil.
func (k skipped) notices() []report.Notice {
	n := k.total()
	if n == 0 {
		return nil
	}
	var parts []string
	for reason, label := range []string{"unreadable", "from a newer version", "made with another digest key", "of another store key"} {
		if k[reason] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", k[reason], label))
		}
	}
	noun := "records"
	if n == 1 {
		noun = "record"
	}
	return []report.Notice{{
		Kind:    report.NoticeStoreRecordSkipped,
		Message: fmt.Sprintf("skipped %d stored %s that cannot be compared (%s); they are kept", n, noun, strings.Join(parts, ", ")),
	}}
}

// loaded is a usable record.
type loaded struct {
	path string
	f    *fingerprint.Fingerprint
}

// load decodes the records of keyID, newest file name first, and passes
// each usable one to visit until it returns false.
func (s *local) load(ctx context.Context, keyID string, visit func(loaded) bool) (skipped, error) {
	var sk skipped
	if !storeKeyRE.MatchString(keyID) {
		return sk, nil
	}
	names, err := recordNames(s.recordsDir(keyID))
	if err != nil {
		return sk, err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return sk, err
		}
		p := filepath.Join(s.recordsDir(keyID), name)
		f, err := decodeFile(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue // pruned meanwhile
		case errors.Is(err, fingerprint.ErrNewerVersion):
			sk[skipNewer]++
			continue
		case err != nil:
			sk[skipUnreadable]++
			continue
		case f.Key.ID != keyID:
			sk[skipOtherStoreKey]++
			continue
		case f.DigestKey.ID != s.keyID:
			sk[skipOtherDigestKey]++
			continue
		}
		if !visit(loaded{path: p, f: f}) {
			break
		}
	}
	return sk, nil
}

// recordNames lists the record files in dir, newest id first. A missing
// directory has none.
func recordNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: list records: %w", err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasSuffix(n, recordSuffix) && !strings.HasPrefix(n, tmpPrefix) {
			names = append(names, n)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names, nil
}

func decodeFile(p string) (*fingerprint.Fingerprint, error) {
	fh, err := os.Open(p) //nolint:gosec // a path inside the store directory
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	return fingerprint.Decode(fh)
}

// completedAt parses a record's completion time; ok is false without one.
func completedAt(f *fingerprint.Fingerprint) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, f.Build.CompletedAt)
	return t, err == nil
}

func (s *local) Candidates(ctx context.Context, keyID string, before time.Time) ([]Candidate, []report.Notice, error) {
	var cands []Candidate
	var noTime int
	sk, err := s.load(ctx, keyID, func(r loaded) bool {
		t, ok := completedAt(r.f)
		if !ok {
			noTime++
			return true
		}
		if !t.Before(before) {
			return true
		}
		path := r.path
		cands = append(cands, Candidate{
			ID:          r.f.ID,
			CompletedAt: t,
			Load:        func() (*fingerprint.Fingerprint, error) { return decodeFile(path) },
		})
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	sk[skipUnreadable] += noTime
	sort.SliceStable(cands, func(i, j int) bool {
		if !cands[i].CompletedAt.Equal(cands[j].CompletedAt) {
			return cands[i].CompletedAt.After(cands[j].CompletedAt)
		}
		return cands[i].ID > cands[j].ID
	})
	return cands, sk.notices(), nil
}

func (s *local) ByBuildRef(ctx context.Context, keyID, ref string) (*fingerprint.Fingerprint, error) {
	if ref == "" {
		return nil, ErrNotFound
	}
	var best *fingerprint.Fingerprint
	var bestAt time.Time
	_, err := s.load(ctx, keyID, func(r loaded) bool {
		if r.f.Build.Ref != ref {
			return true
		}
		t, _ := completedAt(r.f)
		if best == nil || t.After(bestAt) || (t.Equal(bestAt) && r.f.ID > best.ID) {
			best, bestAt = r.f, t
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

// Prune applies retention to every key. Files that disappear meanwhile
// (another process pruning) are ignored.
func (s *local) Prune(ctx context.Context) error {
	now := s.now()
	var errs []error
	errs = append(errs, removeStaleTemps(s.dir, now))
	keys, err := os.ReadDir(filepath.Join(s.dir, keysDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !k.IsDir() || !storeKeyRE.MatchString(k.Name()) {
			continue
		}
		errs = append(errs, s.pruneKey(k.Name(), now))
	}
	return errors.Join(errs...)
}

func (s *local) pruneKey(keyID string, now time.Time) error {
	kd, recs := s.keyDir(keyID), s.recordsDir(keyID)
	last, err := lastModified(kd, recs)
	if err != nil {
		return err
	}
	if !last.IsZero() && now.Sub(last) > idleKeyAge {
		return ignoreNotExist(os.RemoveAll(kd))
	}
	errs := []error{removeStaleTemps(kd, now), removeStaleTemps(recs, now)}
	names, err := recordNames(recs)
	if err != nil {
		return err
	}
	if len(names) > keepPerKey {
		for _, n := range names[keepPerKey:] {
			errs = append(errs, ignoreNotExist(os.Remove(filepath.Join(recs, n))))
		}
	}
	return errors.Join(errs...)
}

// lastModified returns the newest modification time of the files in dirs.
func lastModified(dirs ...string) (time.Time, error) {
	var last time.Time
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return time.Time{}, err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fi, err := e.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return time.Time{}, err
			}
			if fi.ModTime().After(last) {
				last = fi.ModTime()
			}
		}
	}
	return last, nil
}

// removeStaleTemps removes ".tmp-*" files in dir older than staleTmp.
func removeStaleTemps(dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ignoreNotExist(err)
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), tmpPrefix) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			errs = append(errs, ignoreNotExist(err))
			continue
		}
		if now.Sub(fi.ModTime()) > staleTmp {
			errs = append(errs, ignoreNotExist(os.Remove(filepath.Join(dir, e.Name()))))
		}
	}
	return errors.Join(errs...)
}

func ignoreNotExist(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
