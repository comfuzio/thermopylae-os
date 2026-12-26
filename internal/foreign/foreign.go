// Package foreign reads files that a less trusted user of the router wrote,
// such as the status of a program that looks at network traffic. If somebody
// breaks into that program, its files must not harm the one that reads them.
// SPDX-License-Identifier: AGPL-3.0-or-later
package foreign

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// Most is how large such a file may be.
const Most = 4 << 20

// ReadFile reads a file like os.ReadFile, but only a regular one, never through
// a link, and not more than Most bytes. A pipe in its place would otherwise make
// the reader wait for good, and a huge file would take all its memory.
func ReadFile(name string) ([]byte, error) { return ReadLarge(name, Most) }

// ReadLarge is ReadFile for files that may have more bytes than Most.
func ReadLarge(name string, most int64) ([]byte, error) {
	f, err := Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New(name + " is too large")
	}
	return b, err
}

// Open opens a regular file for reading, never through a link.
func Open(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	s, err := f.Stat()
	if err == nil && !s.Mode().IsRegular() {
		err = errors.New(name + " is no regular file")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// ReadJSON reads a file with JSON in it, and tells whether that worked. If not,
// v stays as it is, unless the file broke off in the middle.
func ReadJSON(name string, v any) bool {
	b, err := ReadFile(name)
	return err == nil && json.Unmarshal(b, v) == nil
}
