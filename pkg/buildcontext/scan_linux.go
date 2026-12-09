package buildcontext

import (
	"bytes"
	"errors"
	"syscall"
)

func init() { readXattrs = linuxXattrs }

// linuxXattrs lists and reads the extended attributes of name, following
// symlinks (callers never pass one). A filesystem without xattr support has
// none.
func linuxXattrs(name string) (map[string][]byte, error) {
	list, err := xattrCall(func(b []byte) (int, error) { return syscall.Listxattr(name, b) })
	if err != nil || len(list) == 0 {
		return nil, ignoreUnsupported(err)
	}
	out := map[string][]byte{}
	for _, attr := range bytes.Split(bytes.TrimRight(list, "\x00"), []byte{0}) {
		if len(attr) == 0 || !keepXattr(string(attr)) {
			continue
		}
		a := string(attr)
		v, err := xattrCall(func(b []byte) (int, error) { return syscall.Getxattr(name, a, b) })
		if errors.Is(err, syscall.ENODATA) {
			continue // removed since it was listed
		}
		if err != nil {
			return nil, ignoreUnsupported(err)
		}
		out[a] = v
	}
	return out, nil
}

// xattrCall runs a size-probing xattr call, retrying when the value grew
// between the probe and the read.
func xattrCall(call func([]byte) (int, error)) ([]byte, error) {
	for range 8 {
		n, err := call(nil)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
		buf := make([]byte, n)
		n, err = call(buf)
		if errors.Is(err, syscall.ERANGE) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	return nil, syscall.ERANGE
}

func ignoreUnsupported(err error) error {
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		return nil
	}
	return err
}
