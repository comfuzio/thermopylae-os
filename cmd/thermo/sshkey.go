package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strings"
	"time"
)

// Logging in over SSH needs a key: passwords are off. Typing a key on a
// router's own keyboard is hopeless, so it can come from a place that shows
// everybody's public keys.

var (
	sshKey   = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-[a-z0-9-]+|sk-[a-z0-9@.-]+) ([A-Za-z0-9+/]+=*)( [^\x00-\x1f\x7f]*)?$`)
	keyOwner = regexp.MustCompile(`^(github|codeberg):([A-Za-z0-9][A-Za-z0-9_.-]{0,38})$`)
	keyHosts = map[string]string{"github": "https://github.com", "codeberg": "https://codeberg.org"}
)

const keyHelp = "type github:NAME, codeberg:NAME, or a key that starts with ssh-ed25519"

// fingerprint is how ssh-keygen -l and GitHub show a key. It also checks it.
func fingerprint(key string) (string, error) {
	m := sshKey.FindStringSubmatch(key)
	if m == nil {
		return "", errors.New("that is not an SSH public key")
	}
	b, err := base64.StdEncoding.DecodeString(m[2])
	if err != nil {
		return "", errors.New("this SSH key is damaged")
	}
	// Inside are its type and its numbers, each after its length: a key that was
	// cut off, or mixed up with another, does not add up.
	n := 0
	for rest := b; len(rest) > 0; n++ {
		if len(rest) < 4 || uint64(len(rest)-4) < uint64(binary.BigEndian.Uint32(rest)) {
			return "", errors.New("this SSH key is cut off")
		}
		end := 4 + int(binary.BigEndian.Uint32(rest))
		if n == 0 && string(rest[4:end]) != m[1] {
			return "", errors.New("this SSH key is damaged")
		}
		rest = rest[end:]
	}
	if n < 2 {
		return "", errors.New("this SSH key is cut off")
	}
	h := sha256.Sum256(b)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:]), nil
}

// findKeys turns what someone typed into public keys: a key, or a name at one
// of keyHosts.
func findKeys(s string) ([]string, error) {
	m := keyOwner.FindStringSubmatch(s)
	if m == nil {
		if !strings.Contains(s, " ") {
			return nil, errors.New(keyHelp)
		}
		_, err := fingerprint(s)
		return []string{s}, err
	}
	c := http.Client{Timeout: 20 * time.Second}
	r, err := c.Get(keyHosts[m[1]] + "/" + m[2] + ".keys")
	if err != nil {
		return nil, fmt.Errorf("%s cannot be reached. Is the router online?", m[1])
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s knows nobody named %s", m[1], m[2])
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered: %s", m[1], r.Status)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	var keys []string
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) >= 2 {
			k := f[0] + " " + f[1] + " " + s
			if _, err := fingerprint(k); err == nil {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s has no SSH key at %s", m[2], m[1])
	}
	return keys, nil
}

// chooseKeys finds keys and shows them. A mistyped name is someone else, who
// would get in, so keys that were fetched need a yes.
func chooseKeys(s, name string) ([]string, error) {
	keys, err := findKeys(s)
	if err != nil {
		return nil, err
	}
	if !keyOwner.MatchString(s) {
		return keys, nil
	}
	fmt.Printf("\nThe SSH keys of %s:\n", s)
	for _, k := range keys {
		f, _ := fingerprint(k)
		fmt.Printf("  %s  %s\n", strings.Fields(k)[0], f)
	}
	yes := false
	err = ask("Is this you? Whoever has these keys can log in as "+name+" (y/n)", "", func(a string) error {
		yes = a == "y" || a == "Y"
		if !yes && a != "n" && a != "N" {
			return errors.New("type y or n")
		}
		return nil
	})
	if err == nil && !yes {
		err = errors.New("nothing was added")
	}
	return keys, err
}

// addKeys lets keys in. It writes as that user, so a link in their home
// directory leads to nothing that they could not write themselves.
func addKeys(name string, keys []string) error {
	return tool(strings.Join(keys, "\n")+"\n", "runuser", "-u", name, "--", "sh", "-c", `set -e; umask 077
cd "$(getent passwd "$(id -u)" | cut -d: -f6)"; mkdir -p .ssh; touch .ssh/authorized_keys
new=$(cat; echo .); { sed -e '$a\' .ssh/authorized_keys; printf %s "${new%.}"; } | awk 'NF == 0 || !seen[$0]++' > .ssh/authorized_keys.new
mv .ssh/authorized_keys.new .ssh/authorized_keys`)
}

// sshKeys is thermo ssh-key: the keys of a user, or a new one.
func sshKeys(args []string) error {
	name := os.Getenv("SUDO_USER")
	if len(args) >= 2 && args[0] == "-user" {
		name, args = args[1], args[2:]
	}
	if os.Geteuid() != 0 {
		return errors.New("this needs root: use sudo thermo ssh-key")
	}
	if name == "" {
		name = "root"
	}
	if _, err := user.Lookup(name); err != nil || strings.HasPrefix(name, "-") {
		return fmt.Errorf("there is no user %s", name)
	}
	if len(args) == 0 {
		b, err := exec.Command("runuser", "-u", name, "--", "sh", "-c", `f=$(getent passwd "$(id -u)" | cut -d: -f6)/.ssh/authorized_keys; [ ! -e "$f" ] || cat "$f"`).Output()
		if err != nil {
			return err
		}
		n := 0
		for line := range strings.Lines(string(b)) {
			if f, err := fingerprint(strings.TrimSpace(line)); err == nil {
				k := strings.SplitN(strings.TrimSpace(line), " ", 3)
				fmt.Println(strings.Join(append([]string{k[0], f}, k[2:]...), "  "))
				n++
			}
		}
		if n == 0 {
			fmt.Printf("%s has no SSH key, so cannot log in over SSH. To add one: sudo thermo ssh-key add github:NAME\n", name)
		}
		return nil
	}
	if args[0] != "add" || len(args) < 2 {
		return errors.New("usage: thermo ssh-key [-user NAME] [add github:NAME | add codeberg:NAME | add KEY]")
	}
	keys, err := chooseKeys(strings.Join(args[1:], " "), name)
	if err != nil {
		return err
	}
	if err := addKeys(name, keys); err != nil {
		return err
	}
	fmt.Printf("%s can log in over SSH now.\n", name)
	return nil
}
