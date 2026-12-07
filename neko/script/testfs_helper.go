// testfs_helper.go gives tests (and callers migrating off raw paths) a way to
// keep using one on-disk directory for both the registry file and the script
// sources.
package registry

import "github.com/RuiCat/Neko/vfs"

// NewOnDisk is a convenience wrapper: it serves everything from one on-disk
// directory, with scripts.json at the root and sources under scriptsSubdir ("" or
// "." means the same directory).
//
// It exists so the dozens of call sites that used to pass (dataDir, scriptsDir)
// keep working while the storage layer becomes a vfs.FS. Callers that need a
// different split pass an FS and relative paths to New directly.
func NewOnDisk(store RegistryStore, machine RegistryEngine, fs vfs.FS, registryFile, scriptsSubdir string) (*Registry, error) {
	return New(store, machine, fs, registryFile, scriptsSubdir)
}

var _ = vfs.ErrInvalidPath
