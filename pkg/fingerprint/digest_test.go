package fingerprint

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
)

// testKey is a fixed, synthetic 32-byte key.
func testKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

func mustKeyer(t testing.TB, key []byte) *Keyer {
	t.Helper()
	k, err := NewKeyer(key)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNewKeyerRejectsShortKey(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewKeyer(make([]byte, n)); err == nil {
			t.Errorf("NewKeyer(%d bytes) = nil error, want an error", n)
		}
	}
	if _, err := NewKeyer(make([]byte, 32)); err != nil {
		t.Errorf("NewKeyer(32 bytes) = %v", err)
	}
}

func TestNewKeyerCopiesKey(t *testing.T) {
	key := testKey()
	k := mustKeyer(t, key)
	before := k.Digest(KindArg, "A", []byte("1"))
	key[0] ^= 0xff
	if got := k.Digest(KindArg, "A", []byte("1")); got != before {
		t.Fatal("Keyer changed after the caller modified its key slice")
	}
}

func TestDigestDomainSeparation(t *testing.T) {
	k := mustKeyer(t, testKey())
	a := k.Digest(KindArg, "A", []byte("1b"))
	b := k.Digest(KindArg, "A1", []byte("b"))
	c := k.Digest(KindEnv, "A", []byte("1b"))
	if a == b || a == c || b == c {
		t.Fatalf("digests collide across names or kinds: %s %s %s", a, b, c)
	}
	if !strings.HasPrefix(a, "hmac:") || len(a) != len("hmac:")+64 {
		t.Fatalf("digest %q, want hmac: and 64 hex digits", a)
	}
	other := mustKeyer(t, bytes.Repeat([]byte{7}, 32))
	if other.Digest(KindArg, "A", []byte("1b")) == a {
		t.Fatal("digests of different keys are equal")
	}
}

// TestDigestKnownVector guards the digest format: a change here invalidates
// every stored fingerprint and needs a new algorithm id.
func TestDigestKnownVector(t *testing.T) {
	k := mustKeyer(t, testKey())
	const want = "hmac:e466476410a727845b8b4d555a8a8c173c554e76c50071ca0422c90b3d64950c"
	if got := k.Digest(KindArg, "GO_VERSION", []byte("1.24")); got != want {
		t.Fatalf("Digest = %s, want %s", got, want)
	}
}

func TestKeyIDStable(t *testing.T) {
	k := mustKeyer(t, testKey())
	const want = "k1:d62cdb5be2d62647"
	if got := k.ID(); got != want {
		t.Fatalf("ID = %s, want %s", got, want)
	}
	if mustKeyer(t, testKey()).ID() != k.ID() {
		t.Fatal("ID differs for the same key")
	}
	if mustKeyer(t, bytes.Repeat([]byte{7}, 32)).ID() == k.ID() {
		t.Fatal("ID equal for different keys")
	}
}

func TestKeyerDoesNotPrintKey(t *testing.T) {
	key := bytes.Repeat([]byte{0xab}, 32)
	k := mustKeyer(t, key)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%q"} {
		out := fmt.Sprintf(verb, k)
		if strings.Contains(strings.ToLower(out), "abab") || strings.Contains(out, "\xab\xab") || strings.Contains(out, "171 171") {
			t.Errorf("Sprintf(%s) = %q exposes the key", verb, out)
		}
	}
}

func TestFileLeafCoversMetadata(t *testing.T) {
	k := mustKeyer(t, testKey())
	base := buildcontext.Entry{Path: "a/x", Type: buildcontext.TypeFile, Mode: 0o644, Size: 1, Content: sha256.Sum256([]byte("x"))}
	leaf := k.FileLeaf(base)

	moved := base
	moved.Path = "b/y"
	if k.FileLeaf(moved) != leaf {
		t.Error("leaf depends on the path; identical subtrees must hash alike")
	}
	moved.ModTime = moved.ModTime.AddDate(1, 0, 0)
	if k.FileLeaf(moved) != leaf {
		t.Error("leaf depends on the modification time")
	}

	variants := map[string]func(*buildcontext.Entry){
		"mode":    func(e *buildcontext.Entry) { e.Mode = 0o755 },
		"size":    func(e *buildcontext.Entry) { e.Size = 2 },
		"content": func(e *buildcontext.Entry) { e.Content = sha256.Sum256([]byte("y")) },
		"type":    func(e *buildcontext.Entry) { e.Type = buildcontext.TypeOther },
		"link":    func(e *buildcontext.Entry) { e.Link = "t" },
		"xattrs":  func(e *buildcontext.Entry) { e.HasXattrs = true; e.Xattrs = sha256.Sum256([]byte("u")) },
	}
	for name, mod := range variants {
		e := base
		mod(&e)
		if k.FileLeaf(e) == leaf {
			t.Errorf("leaf ignores %s", name)
		}
	}
	if mustKeyer(t, bytes.Repeat([]byte{7}, 32)).FileLeaf(base) == leaf {
		t.Error("leaf is not keyed")
	}
}
