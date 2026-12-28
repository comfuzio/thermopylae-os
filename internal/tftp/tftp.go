// Package tftp keeps files for IP phones, switches and other devices, and serves
// them over TFTP. The web interface stores the files; Run, a service of its own
// without other rights than its port, reads them, and nobody can write over the
// network. SPDX-License-Identifier: AGPL-3.0-or-later
package tftp

import (
	"archive/zip"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	Unit     = "thermo-tftp.service"
	Dir      = "/var/lib/thermopylae-tftp"           // the files
	WishFile = "/run/thermopylae/services/tftp.json" // written by thermo-netd, read by Run
	LogFile  = "/run/thermo-tftp/requests.json"      // who asked for what, written by Run
	MostFile = 500 << 20                             // bytes of one file
	MostAll  = 2 << 30                               // of all together
	reserve  = 1 << 30                               // what must stay free on the disk
	mostList = 5000                                  // files
)

// Wish says where to serve, and until when.
type Wish struct {
	Addresses []netip.Addr `json:"addresses"`      // the router's, in the chosen networks
	Until     time.Time    `json:"until,omitzero"` // zero: until it is turned off
}

type File struct {
	Name string    `json:"name"` // with its folder, such as Ringtones/bell.raw
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
}

// Refused is an error for the user to read.
type Refused struct{ Text string }

func (r *Refused) Error() string { return r.Text }

func refuse(f string, a ...any) error { return &Refused{fmt.Sprintf(f, a...)} }

// Busy is the answer while another file is being stored.
var Busy = errors.New("another file is being stored, please try again when it is done")

// CheckName tells whether a file can have this name. Hidden files are ours.
func CheckName(name string) error {
	parts := strings.Split(name, "/")
	ok := name != "" && len(name) <= 250 && len(parts) <= 5 && utf8.ValidString(name)
	for _, p := range parts {
		ok = ok && p != "" && p[0] != '.' && !strings.ContainsFunc(p, func(r rune) bool { return r == '\\' || !unicode.IsPrint(r) })
	}
	if !ok {
		return refuse("the name %.100q cannot be used: at most 250 characters and 4 folders, no part of it may start with a dot, and no \\", name)
	}
	return nil
}

// Store is the folder with the files.
type Store struct {
	Dir string
	mu  sync.Mutex // one change at a time, so that the limits hold
	// Free is what is left on the disk. Tests replace it.
	Free func(dir string) (int64, error)
}

// Free is what programs without special rights can still store.
func Free(dir string) (int64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, err
	}
	return int64(s.Bavail) * int64(s.Bsize), nil
}

// List returns every file, by name.
func (s *Store) List() ([]File, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return list(root)
}

func list(root *os.Root) ([]File, error) {
	out := []File{}
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // it was just deleted
		case err != nil:
			return err
		case p != "." && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, File{p, i.Size(), i.ModTime().UTC().Truncate(time.Second)})
		return nil
	})
	slices.SortFunc(out, func(a, b File) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	return out, err
}

// begin locks the folder, clears what an earlier attempt left, and says how many
// more bytes and files it may get.
func (s *Store) begin() (root *os.Root, room int64, files int, err error) {
	if !s.mu.TryLock() {
		return nil, 0, 0, Busy
	}
	defer func() {
		if err != nil {
			s.end(root)
		}
	}()
	if root, err = os.OpenRoot(s.Dir); err != nil {
		return
	}
	if err = root.RemoveAll(tmp); err != nil {
		return
	}
	all, err := list(root)
	if err != nil {
		return
	}
	room = MostAll
	for _, f := range all {
		room -= f.Size
	}
	free, err := s.Free(s.Dir)
	return root, max(0, min(room, free-reserve)), mostList - len(all), err
}

func (s *Store) end(root *os.Root) {
	if root != nil {
		root.RemoveAll(tmp)
		root.Close()
	}
	s.mu.Unlock()
}

// tmp is where a file is until it is complete. No device can ask for it.
const tmp = ".new"

// Put stores a file, and replaces one with the same name.
func (s *Store) Put(name string, r io.Reader) error {
	if err := CheckName(name); err != nil {
		return err
	}
	root, room, files, err := s.begin()
	if err != nil {
		return err
	}
	defer s.end(root)
	if files < 1 {
		return refuse("there are %d files already, please delete some first", mostList)
	}
	if _, err := write(root, tmp, r, room); err != nil {
		return err
	}
	return place(root, tmp, name)
}

// write copies at most MostFile bytes, and not more than there is room for.
func write(root *os.Root, name string, r io.Reader, room int64) (int64, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, min(room, MostFile)+1))
	err = errors.Join(err, f.Close())
	switch {
	case err != nil:
		return n, err
	case n > MostFile:
		return n, refuse("the file is too large: at most %d MB each", MostFile>>20)
	case n > room:
		return n, refuse("there is no room for it: at most %d GB together, and 1 GB of the router's disk stays free", MostAll>>30)
	}
	return n, nil
}

func place(root *os.Root, from, name string) error {
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o750); err != nil {
			return refuse("%s cannot be stored: a part of its folder is a file already", name)
		}
	}
	if i, err := root.Lstat(name); err == nil && i.IsDir() {
		return refuse("%s cannot be stored: there is a folder with that name", name)
	}
	return root.Rename(from, name)
}

// Unzip puts the files of a stored .zip in its place, and says how many. If one
// of them is damaged or too large, everything stays as it was.
func (s *Store) Unzip(name string) (int, error) {
	if err := CheckName(name); err != nil {
		return 0, err
	}
	root, room, files, err := s.begin()
	if err != nil {
		return 0, err
	}
	defer s.end(root)
	f, err := root.Open(name)
	if err != nil {
		return 0, refuse("there is no file %s", name)
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return 0, err
	}
	z, err := zip.NewReader(f, i.Size())
	if err != nil {
		return 0, refuse("%s is not a .zip, or it is damaged", name)
	}
	if err := root.Mkdir(tmp, 0o700); err != nil {
		return 0, err
	}
	var names []string
	for _, x := range z.File {
		to := strings.ReplaceAll(x.Name, `\`, "/") // some programs for Windows
		if strings.HasSuffix(to, "/") || strings.HasPrefix(path.Base(to), ".") || strings.HasPrefix(to, "__MACOSX/") {
			continue // folders, and what a Mac adds
		}
		if err := CheckName(to); err != nil {
			return 0, err
		}
		if !x.Mode().IsRegular() {
			return 0, refuse("%s in the .zip is a link or a device, not a file", to)
		}
		if slices.Contains(names, to) {
			return 0, refuse("%s is in the .zip twice", to)
		}
		if names = append(names, to); len(names) > files {
			return 0, refuse("too many files: at most %d together", mostList)
		}
		r, err := x.Open()
		if err != nil {
			return 0, refuse("%s in the .zip cannot be read: %v", to, err)
		}
		in := &source{r: r}
		n, err := write(root, fmt.Sprintf("%s/%d", tmp, len(names)-1), in, room)
		r.Close()
		var no *Refused
		if in.bad {
			return 0, refuse("%s in the .zip is damaged", to)
		} else if errors.As(err, &no) {
			return 0, refuse("%s in the .zip: %s", to, no.Text)
		} else if err != nil {
			return 0, err
		}
		room -= n
	}
	if len(names) == 0 {
		return 0, refuse("there are no files in %s", name)
	}
	for i, to := range names {
		if err := place(root, fmt.Sprintf("%s/%d", tmp, i), to); err != nil {
			return i, err
		}
	}
	if slices.Contains(names, name) {
		return len(names), nil // it held one with its own name
	}
	return len(names), root.Remove(name)
}

// source remembers whether reading failed, which is not the router's fault.
type source struct {
	r   io.Reader
	bad bool
}

func (s *source) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	s.bad = s.bad || err != nil && err != io.EOF
	return n, err
}

// Delete removes one file, and the folders it leaves empty.
func (s *Store) Delete(name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	root, _, _, err := s.begin()
	if err != nil {
		return err
	}
	defer s.end(root)
	if i, err := root.Lstat(name); err != nil || i.IsDir() {
		return refuse("there is no file %s", name)
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			break // there is more in it
		}
	}
	return nil
}

// Clear removes every file.
func (s *Store) Clear() error {
	root, _, _, err := s.begin()
	if err != nil {
		return err
	}
	defer s.end(root)
	all, err := fs.ReadDir(root.FS(), ".")
	for _, x := range all {
		err = errors.Join(err, root.RemoveAll(x.Name()))
	}
	return err
}
