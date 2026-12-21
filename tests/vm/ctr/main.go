// A tiny container for the VM tests, without anything from the internet.
// "serve" answers HTTP on port 80 with its version and the content of /data/note;
// "eat" takes memory until it is stopped. SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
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
