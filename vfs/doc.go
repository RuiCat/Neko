// Package vfs is the file-system interface the engine programs against.
//
// Why it exists: the engine must eventually keep its business files in the
// database (scripts, templates, imported content), so that they can be
// isolated per entity, audited, and backed up with the entity's own store.
// Doing that directly with os.* makes the storage decision leak into every
// package. This interface is the seam.
//
// Two implementations are planned:
//
//	osfs.FS   direct pass-through to the host file system (this package)
//	store/vfs a database-backed tree with content addressing and audit rows
//
// The interface deliberately mirrors os/filepath semantics so callers read the
// same as before:
//
//	paths use '/'        absolute means "from the scope root"
//	'..' is rejected     no symlinks exist in the virtual tree
//	err wraps fs.ErrNotExist so callers keep using errors.Is
//
// It is NOT a full os.File API: the engine only reads whole files, writes whole
// files, lists directories and stats. Streaming (needed for GB-scale assets
// like the emote library) is deliberately out of scope — those stay on the real
// file system behind a separate asset interface.
package vfs
