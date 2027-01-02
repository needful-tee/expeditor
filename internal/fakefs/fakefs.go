// Package fakefs implements a file system that fails on purpose, to test conditions that are hard to reproduce with
// real files.
package fakefs

import (
	"io/fs"
)

// StatError returns a file system that opens the files of the given one, except that [fs.File.Stat] fails with the
// given error on every file that it opens.
func StatError(fsys fs.FS, err error) fs.FS {
	return errFS{FS: fsys, statErr: err}
}

// errFS wraps an [fs.FS] so that the files opened from it fail on Stat.
type errFS struct {
	fs.FS

	statErr error
}

func (e errFS) Open(name string) (fs.File, error) {
	f, err := e.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return errFile{File: f, statErr: e.statErr}, nil
}

// errFile overrides Stat to simulate a failure of the fstat system call.
type errFile struct {
	fs.File

	statErr error
}

func (f errFile) Stat() (fs.FileInfo, error) {
	return nil, f.statErr
}
