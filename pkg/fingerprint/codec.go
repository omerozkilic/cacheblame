package fingerprint

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// maxDecoded bounds the decompressed size Decode accepts. A 50 000-file
// context encodes to a few MB; the bound only stops runaway input.
const maxDecoded = 256 << 20

// Errors returned by Decode.
var (
	// ErrNewerVersion marks a fingerprint written by a newer schema
	// version; it is skipped, never deleted.
	ErrNewerVersion = errors.New("fingerprint: newer schema version")
	// ErrWrongKind marks a document that is not a fingerprint.
	ErrWrongKind = errors.New("fingerprint: not a cacheblame fingerprint")
)

// Encode writes f as gzip-compressed JSON. The output is deterministic:
// struct fields in declaration order, map keys sorted, and a gzip header
// without name, comment or modification time.
func Encode(w io.Writer, f *Fingerprint) error {
	if f == nil {
		return errors.New("fingerprint: encode nil fingerprint")
	}
	if f.Kind != Kind || f.SchemaVersion != SchemaVersion {
		return fmt.Errorf("fingerprint: encode %q schema version %d, want %q %d", f.Kind, f.SchemaVersion, Kind, SchemaVersion)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(f); err != nil {
		return fmt.Errorf("fingerprint: encode: %w", err)
	}
	zw := gzip.NewWriter(w)
	if _, err := zw.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("fingerprint: encode: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("fingerprint: encode: %w", err)
	}
	return nil
}

// Decode reads a fingerprint written by Encode. It returns ErrWrongKind for
// another kind of document and ErrNewerVersion for a newer schema version.
// Unknown fields, and trailing elements of context rows, are ignored, so
// additive changes within v1 stay readable.
func Decode(r io.Reader) (*Fingerprint, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("fingerprint: decode: %w", err)
	}
	zr.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(zr, maxDecoded+1))
	if err != nil {
		return nil, fmt.Errorf("fingerprint: decode: %w", err)
	}
	if len(data) > maxDecoded {
		return nil, fmt.Errorf("fingerprint: decode: larger than %d bytes", maxDecoded)
	}

	var hdr struct {
		Kind          string `json:"kind"`
		SchemaVersion int    `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &hdr); err != nil {
		return nil, fmt.Errorf("fingerprint: decode: %w", err)
	}
	switch {
	case hdr.Kind != Kind:
		return nil, ErrWrongKind
	case hdr.SchemaVersion > SchemaVersion:
		return nil, fmt.Errorf("%w %d (this version reads %d)", ErrNewerVersion, hdr.SchemaVersion, SchemaVersion)
	case hdr.SchemaVersion < 1:
		return nil, fmt.Errorf("fingerprint: decode: schema version %d", hdr.SchemaVersion)
	}

	var f Fingerprint
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("fingerprint: decode: %w", err)
	}
	return &f, nil
}

// MarshalJSON writes a row: [name, mode, size, hash] or
// [name, mode, size, hash, xattrs] for a file, [name, "l", target] for a
// symlink and [name, "o", mode] or [name, "o", mode, xattrs] otherwise.
func (n Node) MarshalJSON() ([]byte, error) {
	var row []any
	switch n.Type {
	case NodeFile:
		row = []any{n.Name, n.Mode, n.Size, n.Hash}
	case NodeSymlink:
		return json.Marshal([]any{n.Name, tagSymlink, n.Link})
	case NodeOther:
		row = []any{n.Name, tagOther, n.Mode}
	default:
		return nil, fmt.Errorf("fingerprint: row %q has unknown type %d", n.Name, n.Type)
	}
	if n.Xattrs != "" {
		row = append(row, n.Xattrs)
	}
	return json.Marshal(row)
}

// UnmarshalJSON reads a row written by MarshalJSON. Elements after the known
// ones are ignored.
func (n *Node) UnmarshalJSON(b []byte) error {
	var row []json.RawMessage
	if err := json.Unmarshal(b, &row); err != nil {
		return fmt.Errorf("context row: %w", err)
	}
	if len(row) < 2 {
		return fmt.Errorf("context row has %d elements", len(row))
	}
	var out Node
	if err := json.Unmarshal(row[0], &out.Name); err != nil {
		return fmt.Errorf("context row name: %w", err)
	}
	var tag string
	if json.Unmarshal(row[1], &tag) == nil {
		switch tag {
		case tagSymlink:
			out.Type = NodeSymlink
			if len(row) < 3 {
				return fmt.Errorf("context row %q: symlink without target", out.Name)
			}
			if err := json.Unmarshal(row[2], &out.Link); err != nil {
				return fmt.Errorf("context row %q: %w", out.Name, err)
			}
		case tagOther:
			out.Type = NodeOther
			if len(row) < 3 {
				return fmt.Errorf("context row %q: no mode", out.Name)
			}
			if err := unmarshalAll(row[2:], &out.Mode, &out.Xattrs); err != nil {
				return fmt.Errorf("context row %q: %w", out.Name, err)
			}
		default:
			return fmt.Errorf("context row %q: unknown type %q", out.Name, tag)
		}
		*n = out
		return nil
	}
	out.Type = NodeFile
	if len(row) < 4 {
		return fmt.Errorf("context row %q: file row has %d elements", out.Name, len(row))
	}
	if err := unmarshalAll(row[1:], &out.Mode, &out.Size, &out.Hash, &out.Xattrs); err != nil {
		return fmt.Errorf("context row %q: %w", out.Name, err)
	}
	*n = out
	return nil
}

// unmarshalAll decodes the leading elements of raw into dst, as many as
// both have.
func unmarshalAll(raw []json.RawMessage, dst ...any) error {
	for i := 0; i < len(raw) && i < len(dst); i++ {
		if err := json.Unmarshal(raw[i], dst[i]); err != nil {
			return err
		}
	}
	return nil
}
