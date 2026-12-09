package fingerprint

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"

	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
)

// KeySize is the length of a digest key in bytes.
const KeySize = 32

// Digest kinds (design §4.2). The kind is part of every keyed digest, so equal
// values of different kinds never produce equal digests.
const (
	KindArg        = "arg"
	KindEnv        = "env"
	KindLabel      = "label"
	KindInstr      = "instr"
	KindFile       = "file"
	KindTree       = "tree"
	KindDockerfile = "dockerfile"
	KindIgnore     = "ignore"
)

// DigestAlg is the algorithm of every keyed digest, as recorded in
// Fingerprint.DigestKey.
const DigestAlg = "hmac-sha256"

// Algorithm ids of the normalizations behind each digest kind. A change to a
// normalization gets a new id, so only that comparison becomes "not
// comparable".
const (
	AlgFile        = "cb-file/1"
	AlgInstruction = "cb-instr/1"
	AlgValue       = "cb-value/1"
)

const (
	digestPrefix = "hmac:"
	keyIDPrefix  = "k1:"
	keyIDLabel   = "cacheblame/key-id/v1"
	domain       = "cb1"
)

// Keyer makes keyed digests (HMAC-SHA256) of values that must be compared
// across builds without being stored. It never prints its key.
type Keyer struct {
	key []byte
}

// NewKeyer returns a Keyer for key, which must be exactly 32 bytes. The key
// is copied.
func NewKeyer(key []byte) (*Keyer, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("fingerprint: digest key is %d bytes, want %d", len(key), KeySize)
	}
	return &Keyer{key: append([]byte(nil), key...)}, nil
}

// ID identifies the key without revealing it: "k1:" and the hex of the first
// 8 bytes of HMAC(K, "cacheblame/key-id/v1"). Records with different ids are
// not compared for values.
func (k *Keyer) ID() string {
	m := hmac.New(sha256.New, k.key)
	m.Write([]byte(keyIDLabel))
	return keyIDPrefix + hex.EncodeToString(m.Sum(nil)[:8])
}

// Digest returns "hmac:" and the hex of
// HMAC(K, "cb1" ‖ 0 ‖ kind ‖ 0 ‖ name ‖ 0 ‖ value).
func (k *Keyer) Digest(kind, name string, value []byte) string {
	sum := k.sum(kind, name, value)
	return digestPrefix + hex.EncodeToString(sum[:])
}

// FileLeaf returns the keyed leaf digest of one context entry (kind "file",
// algorithm cb-file/1): an HMAC over its type, mode, size, plain content
// hash, symlink target and xattr digest. The path and the modification time
// are not part of it, so identical subtrees have identical digests wherever
// they are. It suits buildcontext.BuildTree and Table.Select.
func (k *Keyer) FileLeaf(e buildcontext.Entry) [32]byte {
	return k.sum(KindFile, "", leafValue(e))
}

// contentLeaf is FileLeaf without the mode and the xattrs, which the context
// table records separately; it backs the per-file row hash, so a content
// change and a mode change can be told apart.
func (k *Keyer) contentLeaf(e buildcontext.Entry) [32]byte {
	e.Mode = 0
	e.HasXattrs = false
	e.Xattrs = [32]byte{}
	return k.FileLeaf(e)
}

// short returns the first 64 bits of a keyed digest of value as 16 hex
// digits.
func (k *Keyer) short(kind, name string, value []byte) string {
	sum := k.sum(kind, name, value)
	return hex.EncodeToString(sum[:8])
}

func (k *Keyer) sum(kind, name string, value []byte) [32]byte {
	m := k.mac()
	m.Write([]byte(domain))
	m.Write([]byte{0})
	m.Write([]byte(kind))
	m.Write([]byte{0})
	m.Write([]byte(name))
	m.Write([]byte{0})
	m.Write(value)
	var out [32]byte
	copy(out[:], m.Sum(nil))
	return out
}

func (k *Keyer) mac() hash.Hash { return hmac.New(sha256.New, k.key) }

// leafValue is the cb-file/1 encoding of an entry: type (1 byte), mode
// (2 bytes), size (8 bytes), content hash (32 bytes), xattr flag (1 byte),
// xattr digest (32 bytes), then the symlink target.
func leafValue(e buildcontext.Entry) []byte {
	b := make([]byte, 0, 76+len(e.Link))
	b = append(b, byte(e.Type))
	b = binary.BigEndian.AppendUint16(b, e.Mode)
	b = binary.BigEndian.AppendUint64(b, uint64(e.Size)) //nolint:gosec // sizes are non-negative
	b = append(b, e.Content[:]...)
	if e.HasXattrs {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = append(b, e.Xattrs[:]...)
	b = append(b, e.Link...)
	return b
}

// String describes the Keyer by its id only.
func (k *Keyer) String() string { return "fingerprint.Keyer(" + k.ID() + ")" }

// GoString describes the Keyer by its id only.
func (k *Keyer) GoString() string { return k.String() }

// Format prints the Keyer by its id only, whatever the verb.
func (k *Keyer) Format(s fmt.State, _ rune) { _, _ = fmt.Fprint(s, k.String()) }
