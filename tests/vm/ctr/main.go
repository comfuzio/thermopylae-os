// A tiny container for the VM tests, without anything from the internet.
// "serve" answers HTTP on port 80 with its version and the content of /data/note;
// "eat" takes memory until it is stopped. The others try to get out: "dial" tells
// which addresses answer, "fill" writes until the disk says no, "subvolume" makes a
// btrfs subvolume, "cache" is a small LanCache. SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var version = "1" // set with -ldflags

func main() {
	what := "serve"
	if len(os.Args) > 1 {
		what = os.Args[1]
	}
	switch what {
	case "eat":
		var all [][]byte
		for {
			b := make([]byte, 16<<20)
			for i := range b { // touched, with data that does not compress
				b[i] = byte(i*7919 + len(all)*31 + i>>9)
			}
			all = append(all, b)
			fmt.Printf("%d MB\n", len(all)*16)
			time.Sleep(50 * time.Millisecond)
		}
	case "dial": // HOST:PORT ...: open, refused, or no answer
		said := make([]chan string, len(os.Args)-2)
		for i, a := range os.Args[2:] {
			said[i] = make(chan string, 1)
			go func() {
				c, err := net.DialTimeout("tcp", a, 2*time.Second)
				switch {
				case err == nil:
					c.Close()
					said[i] <- a + " open"
				case errors.Is(err, syscall.ECONNREFUSED):
					said[i] <- a + " refused"
				default:
					said[i] <- a + " no answer"
				}
			}()
		}
		for _, c := range said {
			fmt.Println(<-c)
		}
	case "fill": // FILE MB: how much of it could be written
		mb, _ := strconv.Atoi(os.Args[3])
		f, err := os.Create(os.Args[2])
		n := 0
		for b := make([]byte, 1<<20); err == nil && n < mb; n++ {
			rand.Read(b)
			if _, err = f.Write(b); err == nil {
				err = f.Sync()
			}
		}
		fmt.Printf("%d MB, %v\n", n, err)
		os.Remove(os.Args[2])
	case "subvolume": // DIR NAME [free]: "free" asks for one that is in no quota group
		dir, err := os.Open(os.Args[2])
		if err == nil {
			err = subvolume(dir, os.Args[3], len(os.Args) > 4)
		}
		fmt.Println("subvolume:", err)
	case "cache": // what the router needs of LanCache: a sign of life, a log, and files that are kept
		var mu sync.Mutex
		http.HandleFunc("/lancache-heartbeat", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-LanCache-Processed-By", "test")
			w.WriteHeader(http.StatusNoContent)
		})
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			path, state := "/data/cache/"+strings.ReplaceAll(r.URL.Path, "/", "_"), "HIT"
			b, err := os.ReadFile(path)
			if err != nil {
				b, state = make([]byte, 1<<20), "MISS"
				err = os.WriteFile(path, b, 0o644)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if f, err := os.OpenFile("/data/logs/access.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				fmt.Fprintf(f, "[steam] %s / - - - [x] \"GET %s HTTP/1.1\" 200 %d \"-\" \"test\" \"%s\" \"%s\" \"-\"\n", r.RemoteAddr, r.URL.Path, len(b), state, r.Host)
				f.Close()
			}
			w.Header().Set("X-Cache", state)
			w.Write(b)
		})
		fmt.Println(http.ListenAndServe(":80", nil))
		os.Exit(1)
	case "serve":
		if note := os.Getenv("NOTE"); note != "" {
			if _, err := os.Stat("/data/note"); err != nil {
				os.WriteFile("/data/note", []byte(note), 0o644) // kept in the volume
			}
		}
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			note, _ := os.ReadFile("/data/note")
			fmt.Fprintf(w, "version=%s uid=%d note=%s\n", version, os.Getuid(), note)
		})
		fmt.Println(http.ListenAndServe(":80", nil))
		os.Exit(1)
	}
}

// subvolume calls BTRFS_IOC_SUBVOL_CREATE_V2, which needs no rights but those on the folder.
func subvolume(dir *os.File, name string, free bool) error {
	var args [4096]byte
	inherit := new([72]byte) // struct btrfs_qgroup_inherit, naming no group
	if free {
		binary.NativeEndian.PutUint64(args[16:], 1<<2) // BTRFS_SUBVOL_QGROUP_INHERIT
		binary.NativeEndian.PutUint64(args[24:], uint64(len(inherit)))
		*(*unsafe.Pointer)(unsafe.Pointer(&args[32])) = unsafe.Pointer(inherit)
	}
	copy(args[56:], name)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, dir.Fd(), 0x50009418, uintptr(unsafe.Pointer(&args))); e != 0 {
		return e
	}
	return nil
}
