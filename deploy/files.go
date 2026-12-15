package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"
)

// MaxVariableFileBytes is the largest { file } a variable reads, the web
// deploy form's attachment limit.
const MaxVariableFileBytes = 256 * 1024

var (
	// ErrFileNotFound is what a ResolveFiles reader returns for a missing file.
	ErrFileNotFound = errors.New("file not found")
	ErrFileTooLarge = fmt.Errorf("file is larger than %d KB", MaxVariableFileBytes/1024)
	ErrFileNotText  = errors.New("file is not text")
	ErrFileEmpty    = errors.New("file is empty")
)

// FileError is a { file } variable whose file couldn't be read or used.
type FileError struct {
	Variable string
	Path     string
	Err      error
}

func (e *FileError) Error() string {
	return fmt.Sprintf("variable %s: %s: %v", e.Variable, e.Path, e.Err)
}

func (e *FileError) Unwrap() error { return e.Err }

// ResolveFiles returns the environment with each { file } variable's Value set
// to the file's contents. File stays set on the variables it reads.
//
// read takes a Variable.File path. It must keep the read inside the folder
// that holds the deploy file, links included. It may stop after
// MaxVariableFileBytes+1 bytes, but must return that many for a larger file,
// so ResolveFiles can refuse it.
func (e Environment) ResolveFiles(read func(path string) ([]byte, error)) (Environment, error) {
	var vars map[string]Variable
	for _, name := range slices.Sorted(maps.Keys(e.Variables)) {
		v := e.Variables[name]
		if v.File == "" {
			continue
		}
		data, err := read(v.File)
		if err == nil {
			data, err = fileValue(data)
		}
		if err != nil {
			return Environment{}, &FileError{Variable: name, Path: v.File, Err: err}
		}
		if vars == nil {
			vars = maps.Clone(e.Variables)
		}
		v.Value = string(data)
		vars[name] = v
	}
	if vars != nil {
		e.Variables = vars
	}
	return e, nil
}

// fileValue refuses anything but text, which encoding/json would silently
// corrupt, and drops a leading byte-order mark, which PEM parsers can't read past.
func fileValue(data []byte) ([]byte, error) {
	if len(data) > MaxVariableFileBytes {
		return nil, ErrFileTooLarge
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, ErrFileNotText
	}
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if len(data) == 0 {
		return nil, ErrFileEmpty
	}
	return data, nil
}
