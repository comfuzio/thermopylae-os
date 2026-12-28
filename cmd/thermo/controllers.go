package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
)

// unifiVersionRun reads the version of UniFi Network, for thermo-unifi-version@NAME.service.
func unifiVersionRun(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo unifi-version-run NAME")
	}
	s, err := readSpec(args[0])
	if err != nil || s.Data == "" {
		return err
	}
	return os.WriteFile(netd.UniFiVersionFile(args[0]), []byte(netd.UniFiVersion(s.Data)), 0o644)
}

// unifiNetworkRun installs the newest UniFi Network in the container of UniFi OS
// Server, for thermo-unifi-network@NAME.service. Ubiquiti's own program does it,
// with Ubiquiti's own file; it also keeps it when the container is made anew.
func unifiNetworkRun(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo unifi-network-run NAME")
	}
	name := args[0]
	if _, err := readSpec(name); err != nil {
		return err
	}
	result := func(r, text string) error {
		b, _ := json.Marshal(netd.ContainerUpdate{Time: time.Now().UTC().Truncate(time.Second), Result: r, Text: text})
		os.WriteFile(netd.UniFiResult(name), b, 0o644)
		log.Printf("%s: %s", r, text)
		if r == "failed" {
			return errors.New(text)
		}
		return nil
	}
	have := func() string {
		out, _ := exec.Command("podman", "exec", name, "uos", "runnable", "current-version", "unifi").Output()
		v, _, _ := strings.Cut(strings.TrimSpace(string(out)), "-")
		return v
	}
	newest, err := netd.NewestUniFi(runtime.GOARCH)
	if err != nil {
		return result("failed", err.Error())
	}
	old := have()
	if old == "" {
		return result("failed", "UniFi OS does not answer yet. Try again in a few minutes")
	}
	if !netd.NewerVersion(newest.Version, old) {
		return result("newest", old)
	}
	log.Printf("installing UniFi Network %s, was %s", newest.Version, old)
	// Its folder for downloads is missing until UniFi OS was set up.
	out, err := exec.Command("podman", "exec", name, "sh", "-c", `mkdir -p /data/uos/tmp && exec uos runnable install unifi --direct-url "$1"`, "sh", newest.URL).CombinedOutput()
	if now := have(); now != newest.Version {
		return result("failed", fmt.Sprintf("version %s was not installed (%v): %.300s", newest.Version, err, lastLine(string(out))))
	}
	return result("updated", newest.Version)
}
