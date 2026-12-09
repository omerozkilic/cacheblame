package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
)

// keyFile is the name of the digest key in the state directory.
const keyFile = "key"

// LoadOrCreateKey returns the local digest key, stateDir/key (design §4.2),
// creating it with 32 random bytes and mode 0600 when it does not exist.
//
// Creation is atomic: the key is written to a temporary file that is then
// linked to its name. When another process wins the race (EEXIST), its key
// is read and returned. Where hard links are unsupported, the key file is
// created with O_EXCL instead.
func LoadOrCreateKey(stateDir string) ([]byte, error) {
	keyPath := filepath.Join(stateDir, keyFile)
	if key, err := readKey(keyPath); !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("store: create the state directory: %w", err)
	}
	key := make([]byte, fingerprint.KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("store: generate the digest key: %w", err)
	}

	tmp, err := writeTemp(stateDir, rand.Reader, key)
	if err != nil {
		return nil, fmt.Errorf("store: write the digest key: %w", err)
	}
	linkErr := os.Link(tmp, keyPath)
	_ = os.Remove(tmp)
	switch {
	case linkErr == nil:
		return key, nil
	case errors.Is(linkErr, fs.ErrExist):
		return readWinnerKey(keyPath)
	}

	// No hard links here: create the file exclusively instead. A reader
	// racing with this write may see a short file and retries.
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the state directory is chosen by the user
	if errors.Is(err, fs.ErrExist) {
		return readWinnerKey(keyPath)
	}
	if err != nil {
		return nil, fmt.Errorf("store: create the digest key: %w", err)
	}
	_, werr := f.Write(key)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return nil, fmt.Errorf("store: write the digest key: %w", err)
	}
	return key, nil
}

// readKey reads a key file and checks its size. Errors never include the
// key's bytes.
func readKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path) //nolint:gosec // the state directory is chosen by the user
	if err != nil {
		return nil, err
	}
	if len(key) != fingerprint.KeySize {
		return nil, fmt.Errorf("store: the digest key has %d bytes, want %d; move it away to start over", len(key), fingerprint.KeySize)
	}
	return key, nil
}

// readWinnerKey reads the key another process created, waiting briefly for
// an O_EXCL writer to finish.
func readWinnerKey(path string) ([]byte, error) {
	var err error
	for range 50 {
		var key []byte
		if key, err = readKey(path); err == nil {
			return key, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, err
}

// keyIDPrefix separates store-key ids from every other hash (design §4.3).
const keyIDPrefix = "cacheblame/store-key/v1\x00"

// KeyID returns the store key that groups records of the same build
// (design §4.3): 32 hex digits of
//
//	sha256("cacheblame/store-key/v1\0" + context + "\0" + dockerfile + "\0" + target + "\0" + platform)
//
// realContext and realDockerfile are absolute, symlink-free paths (Abs and
// EvalSymlinks). On Windows (goos "windows") they are case-folded, because
// its file systems ignore case; target and platform never are.
func KeyID(realContext, realDockerfile, target, platform string, goos string) string {
	if goos == "windows" {
		realContext = strings.ToLower(realContext)
		realDockerfile = strings.ToLower(realDockerfile)
	}
	h := sha256.New()
	for i, s := range []string{realContext, realDockerfile, target, platform} {
		if i == 0 {
			h.Write([]byte(keyIDPrefix))
		} else {
			h.Write([]byte{0})
		}
		h.Write([]byte(s))
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}
