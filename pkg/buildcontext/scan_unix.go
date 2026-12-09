//go:build unix

package buildcontext

import (
	"io/fs"
	"reflect"
	"sync"
	"syscall"
)

// The layout of syscall.Stat_t differs between Unix systems (Linux has Ctim,
// the BSDs and macOS Ctimespec; field types vary), so the fields are located
// once by name.
var statFields = sync.OnceValue(func() (f struct{ ino, dev, ctime []int }) {
	t := reflect.TypeFor[syscall.Stat_t]()
	if sf, ok := t.FieldByName("Ino"); ok {
		f.ino = sf.Index
	}
	if sf, ok := t.FieldByName("Dev"); ok {
		f.dev = sf.Index
	}
	for _, name := range []string{"Ctim", "Ctimespec"} {
		if sf, ok := t.FieldByName(name); ok {
			f.ctime = sf.Index
			break
		}
	}
	return f
})

// sysStat returns the stat key of fi: size, mtime and mode from Go, inode,
// device and ctime from the platform's stat structure.
func sysStat(fi fs.FileInfo) statKey {
	k := statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: uint32(fi.Mode())}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return k
	}
	v := reflect.ValueOf(st).Elem()
	f := statFields()
	if f.ino != nil {
		k.inode = asUint(v.FieldByIndex(f.ino))
	}
	if f.dev != nil {
		k.device = asUint(v.FieldByIndex(f.dev))
	}
	if f.ctime != nil {
		ts := v.FieldByIndex(f.ctime)
		sec, nsec := ts.FieldByName("Sec"), ts.FieldByName("Nsec")
		if sec.IsValid() && nsec.IsValid() {
			k.ctime = int64(asUint(sec))*1e9 + int64(asUint(nsec)) //nolint:gosec // bit-preserving round trip
		}
	}
	return k
}

// asUint returns an integer field's value as uint64, keeping the bits of
// signed values.
func asUint(v reflect.Value) uint64 {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return uint64(v.Int()) //nolint:gosec // bit-preserving: only compared for equality
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint()
	}
	return 0
}
