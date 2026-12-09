package buildcontext

import (
	"crypto/sha256"
	"io"
	"os"
	"sync"
)

var copyBufs = sync.Pool{New: func() any { b := make([]byte, 256<<10); return &b }}

// hashFile returns the SHA-256 of the content of the file at name and the
// number of bytes read.
func hashFile(name string) ([32]byte, int64, error) {
	var sum [32]byte
	f, err := os.Open(name) //nolint:gosec // reading the build context is the purpose
	if err != nil {
		return sum, 0, err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	bp := copyBufs.Get().(*[]byte)
	n, err := io.CopyBuffer(h, f, *bp)
	copyBufs.Put(bp)
	if err != nil {
		return sum, n, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, n, nil
}
