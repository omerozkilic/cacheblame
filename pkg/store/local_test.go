package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

const (
	testKey      = "0123456789abcdef0123456789abcdef"
	otherKey     = "fedcba9876543210fedcba9876543210"
	testDigestID = "k1:00112233aabbccdd"
)

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// record returns a minimal fingerprint of key testKey that completed at
// t0 plus minutes.
func record(id string, minutes int) *fingerprint.Fingerprint {
	return &fingerprint.Fingerprint{
		Kind:          fingerprint.Kind,
		SchemaVersion: fingerprint.SchemaVersion,
		ID:            id,
		DigestKey:     fingerprint.DigestKey{Alg: fingerprint.DigestAlg, ID: testDigestID},
		Key:           fingerprint.KeyRef{ID: testKey, Target: "runtime", Platform: "linux/amd64"},
		Build: fingerprint.BuildMeta{
			Ref:         "default/default/" + id,
			StartedAt:   t0.Add(time.Duration(minutes)*time.Minute - 30*time.Second).Format(time.RFC3339),
			CompletedAt: t0.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339),
			Outcome:     "succeeded",
			Builder:     report.Builder{Name: "default", Node: "default", Driver: "docker"},
			Dockerfile:  fingerprint.DockerfileRef{Path: "Dockerfile"},
		},
	}
}

func openTest(t *testing.T, dir string, now time.Time) Store {
	t.Helper()
	s, err := OpenLocal(dir, Options{Now: func() time.Time { return now }, KeyID: testDigestID})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func recordsDir(dir, key string) string {
	return filepath.Join(dir, "keys", key, "records")
}

func listNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func candidateIDs(cands []Candidate) []string {
	ids := []string{}
	for _, c := range cands {
		ids = append(ids, c.ID)
	}
	return ids
}

func TestPutIsImmutableAndAtomic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	s := openTest(t, dir, time.Now())
	ctx := context.Background()

	if err := s.Put(ctx, record("20261208T100000Z-aaaa0001", 0)); err != nil {
		t.Fatal(err)
	}
	// The same id again never replaces the record.
	dup := record("20261208T100000Z-aaaa0001", 5)
	dup.Build.Ref = "changed"
	if err := s.Put(ctx, dup); err == nil {
		t.Fatal("Put of an existing id succeeded")
	}
	f, err := s.ByBuildRef(ctx, testKey, "default/default/20261208T100000Z-aaaa0001")
	if err != nil {
		t.Fatalf("original record lost: %v", err)
	}
	if f.Build.CompletedAt != record("x", 0).Build.CompletedAt {
		t.Fatal("original record was replaced")
	}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range 8 {
		wg.Go(func() {
			errs[i] = s.Put(ctx, record(fmt.Sprintf("20261208T1001%02dZ-bbbb%04d", i, i), 1+i))
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Put %d: %v", i, err)
		}
	}
	names := listNames(t, recordsDir(dir, testKey))
	if len(names) != 9 {
		t.Fatalf("records = %v, want 9", names)
	}
	for _, n := range names {
		if strings.HasPrefix(n, ".tmp-") || !strings.HasSuffix(n, ".json.gz") {
			t.Errorf("unexpected file %s", n)
		}
	}
	if got := listNames(t, filepath.Join(dir, "keys", testKey)); strings.Join(got, ",") != "key.json,records" {
		t.Errorf("key dir holds %v", got)
	}
	if got := listNames(t, dir); strings.Join(got, ",") != "keys,store.json" {
		t.Errorf("store dir holds %v", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "store.json"))
	if err != nil || strings.TrimSpace(string(data)) != `{"kind":"cacheblame.store","version":1}` {
		t.Errorf("store.json = %q, %v", data, err)
	}
	keyJSON, err := os.ReadFile(filepath.Join(dir, "keys", testKey, "key.json"))
	if err != nil || !strings.Contains(string(keyJSON), `"target":"runtime"`) || strings.Contains(string(keyJSON), dir) {
		t.Errorf("key.json = %q, %v", keyJSON, err)
	}
	if runtime.GOOS != "windows" {
		assertMode(t, dir, 0o700)
		assertMode(t, filepath.Join(dir, "keys", testKey), 0o700)
		assertMode(t, recordsDir(dir, testKey), 0o700)
		assertMode(t, filepath.Join(dir, "store.json"), 0o600)
		assertMode(t, filepath.Join(dir, "keys", testKey, "key.json"), 0o600)
		for _, n := range names {
			assertMode(t, filepath.Join(recordsDir(dir, testKey), n), 0o600)
		}
	}
}

func TestPutRejectsUnsafeNames(t *testing.T) {
	s := openTest(t, t.TempDir(), time.Now())
	for _, f := range []*fingerprint.Fingerprint{
		func() *fingerprint.Fingerprint { r := record("../escape", 0); return r }(),
		func() *fingerprint.Fingerprint { r := record(".hidden", 0); return r }(),
		func() *fingerprint.Fingerprint { r := record("ok", 0); r.Key.ID = "../../x"; return r }(),
		func() *fingerprint.Fingerprint { r := record("ok", 0); r.Key.ID = ""; return r }(),
		nil,
	} {
		if err := s.Put(context.Background(), f); err == nil {
			t.Errorf("Put accepted %+v", f)
		}
	}
}

func TestCandidatesOnlyCompletedBefore(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir, time.Now())
	ctx := context.Background()
	for i, id := range []string{"r1", "r2", "r3", "r4"} {
		if err := s.Put(ctx, record(id, i*10)); err != nil {
			t.Fatal(err)
		}
	}
	// r3 completed at +20 min, exactly when the current build started: not
	// before it.
	cands, notices, err := s.Candidates(ctx, testKey, t0.Add(20*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 0 {
		t.Errorf("notices = %+v", notices)
	}
	if got := strings.Join(candidateIDs(cands), ","); got != "r2,r1" {
		t.Fatalf("candidates = %s, want r2,r1", got)
	}
	if !cands[0].CompletedAt.Equal(t0.Add(10 * time.Minute)) {
		t.Errorf("CompletedAt = %v", cands[0].CompletedAt)
	}
	f, err := cands[0].Load()
	if err != nil || f.ID != "r2" {
		t.Fatalf("Load = %v, %v", f, err)
	}
	if cands, _, err := s.Candidates(ctx, otherKey, t0.Add(time.Hour)); err != nil || len(cands) != 0 {
		t.Errorf("unknown key: %v, %v", cands, err)
	}
}

func TestCandidatesTieBreakByID(t *testing.T) {
	s := openTest(t, t.TempDir(), time.Now())
	ctx := context.Background()
	for _, id := range []string{"b", "c", "a"} {
		if err := s.Put(ctx, record(id, 0)); err != nil {
			t.Fatal(err)
		}
	}
	cands, _, err := s.Candidates(ctx, testKey, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(candidateIDs(cands), ","); got != "c,b,a" {
		t.Fatalf("candidates = %s, want c,b,a", got)
	}
}

func writeGz(t *testing.T, path string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptRecordsSkipped(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir, time.Now())
	ctx := context.Background()
	if err := s.Put(ctx, record("r1-good", 0)); err != nil {
		t.Fatal(err)
	}
	other := record("r6-otherdigest", 60)
	other.DigestKey.ID = "k1:ffffffffffffffff"
	if err := s.Put(ctx, other); err != nil {
		t.Fatal(err)
	}
	wrongStoreKey := record("r7-otherkey", 70)
	wrongStoreKey.Key.ID = otherKey
	var buf bytes.Buffer
	if err := fingerprint.Encode(&buf, wrongStoreKey); err != nil {
		t.Fatal(err)
	}
	rd := recordsDir(dir, testKey)
	if err := os.WriteFile(filepath.Join(rd, "r7-otherkey.json.gz"), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd, "r2-badgzip.json.gz"), []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeGz(t, filepath.Join(rd, "r3-badjson.json.gz"), []byte(`{"kind":`))
	writeGz(t, filepath.Join(rd, "r4-wrongkind.json.gz"), []byte(`{"kind":"cacheblame.report","schemaVersion":1}`))
	writeGz(t, filepath.Join(rd, "r5-newer.json.gz"), []byte(`{"kind":"cacheblame.fingerprint","schemaVersion":2,"id":"r5-newer"}`))
	// In-flight temp files and other names are not records.
	if err := os.WriteFile(filepath.Join(rd, ".tmp-123"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	cands, notices, err := s.Candidates(ctx, testKey, t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(candidateIDs(cands), ","); got != "r1-good" {
		t.Fatalf("candidates = %s, want r1-good", got)
	}
	if len(notices) != 1 || notices[0].Kind != report.NoticeStoreRecordSkipped {
		t.Fatalf("notices = %+v, want one %s", notices, report.NoticeStoreRecordSkipped)
	}
	if !strings.Contains(notices[0].Message, "6") || strings.Contains(notices[0].Message, dir) {
		t.Errorf("notice message = %q", notices[0].Message)
	}
	// Skipped records are never deleted.
	if got := len(listNames(t, rd)); got != 8 {
		t.Errorf("records dir holds %d files, want 8", got)
	}
}

func TestRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	s := openTest(t, dir, now)
	ctx := context.Background()

	// An idle key: its newest file is 91 days old.
	idle := record("idle-1", 0)
	idle.Key.ID = otherKey
	if err := s.Put(ctx, idle); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-91 * 24 * time.Hour)
	idleDir := filepath.Join(dir, "keys", otherKey)
	for _, p := range []string{filepath.Join(idleDir, "key.json"), filepath.Join(idleDir, "records", "idle-1.json.gz")} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	// Temp files: one stale, one in flight.
	rd := recordsDir(dir, testKey)
	if err := os.MkdirAll(rd, 0o700); err != nil {
		t.Fatal(err)
	}
	stale, fresh := filepath.Join(rd, ".tmp-stale"), filepath.Join(rd, ".tmp-fresh")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	twoHours := now.Add(-2 * time.Hour)
	if err := os.Chtimes(stale, twoHours, twoHours); err != nil {
		t.Fatal(err)
	}
	topStale := filepath.Join(dir, ".tmp-key")
	if err := os.WriteFile(topStale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(topStale, twoHours, twoHours); err != nil {
		t.Fatal(err)
	}

	for i := range 25 {
		if err := s.Put(ctx, record(fmt.Sprintf("20261208T10%02d00Z-cccc", i), i)); err != nil {
			t.Fatal(err)
		}
	}
	names := listNames(t, rd)
	var recs []string
	for _, n := range names {
		if strings.HasSuffix(n, ".json.gz") {
			recs = append(recs, n)
		}
	}
	if len(recs) != 20 || recs[0] != "20261208T100500Z-cccc.json.gz" {
		t.Errorf("records = %v, want the newest 20 (05 to 24)", recs)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temp file kept: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("in-flight temp file removed: %v", err)
	}
	if _, err := os.Stat(topStale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale top-level temp file kept: %v", err)
	}
	if _, err := os.Stat(idleDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("idle key dir kept: %v", err)
	}
	// Prune on its own is idempotent and ignores what is already gone.
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPruneOnMissingStore(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "absent"), time.Now())
	if err := s.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	cands, notices, err := s.Candidates(context.Background(), testKey, time.Now())
	if err != nil || len(cands) != 0 || len(notices) != 0 {
		t.Fatalf("Candidates on an empty store = %v, %v, %v", cands, notices, err)
	}
}

func TestByBuildRef(t *testing.T) {
	s := openTest(t, t.TempDir(), time.Now())
	ctx := context.Background()
	for i, id := range []string{"r1", "r2"} {
		if err := s.Put(ctx, record(id, i)); err != nil {
			t.Fatal(err)
		}
	}
	f, err := s.ByBuildRef(ctx, testKey, "default/default/r2")
	if err != nil || f.ID != "r2" {
		t.Fatalf("ByBuildRef = %v, %v", f, err)
	}
	if _, err := s.ByBuildRef(ctx, testKey, "default/default/none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing ref: err = %v, want ErrNotFound", err)
	}
	if _, err := s.ByBuildRef(ctx, otherKey, "default/default/r2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("other key: err = %v, want ErrNotFound", err)
	}
	if _, err := s.ByBuildRef(ctx, testKey, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty ref: err = %v, want ErrNotFound", err)
	}
}

func TestOpenLocalRejectsForeignStore(t *testing.T) {
	for name, content := range map[string]string{
		"other kind":    `{"kind":"something-else","version":1}`,
		"newer version": `{"kind":"cacheblame.store","version":2}`,
		"bad json":      `{`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenLocal(dir, Options{}); err == nil {
				t.Fatal("OpenLocal accepted it")
			}
		})
	}
	if _, err := OpenLocal("", Options{}); err == nil {
		t.Error("OpenLocal accepted an empty directory name")
	}
}

func TestPutHonoursContext(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir, time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Put(ctx, record("r1", 0)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keys")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("canceled Put wrote files: %v", err)
	}
}
