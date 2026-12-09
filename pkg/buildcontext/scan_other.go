//go:build !unix

package buildcontext

import "io/fs"

// sysStat returns the stat key of fi. Without inodes and ctime (Windows and
// other non-Unix systems) both are 0, which makes a hash cache bypass itself.
func sysStat(fi fs.FileInfo) statKey {
	return statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: uint32(fi.Mode())}
}
