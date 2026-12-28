package terminal

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Passes lets a session open terminals without the password again. Whoever
// checks the password at the login makes a pass, and the terminal checks it.
// The web server only keeps it for the session: it can neither make one nor
// change the name in it. A new password makes older passes useless.
type Passes struct {
	Key    string // the file with the secret, only for root; new at each start of the router
	Shadow string // the password file
}

// System is where they are on the router. thermo netd makes the key.
var System = Passes{Key: "/run/thermopylae/terminal.key", Shadow: "/etc/shadow"}

// NewKey makes the secret, unless there is one.
func (p Passes) NewKey() error {
	f, err := os.OpenFile(p.Key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	_, err = f.Write(secret)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(p.Key)
	}
	return err
}

func (p Passes) sum(user string, until int64) ([]byte, error) {
	secret, err := os.ReadFile(p.Key)
	if err != nil {
		return nil, err
	}
	if len(secret) != 32 {
		return nil, errors.New("the key for passes is damaged")
	}
	shadow, err := os.ReadFile(p.Shadow)
	if err != nil {
		return nil, err
	}
	for line := range bytes.Lines(shadow) {
		if f := strings.Split(string(line), ":"); len(f) > 1 && f[0] == user && user != "" {
			m := hmac.New(sha256.New, secret)
			fmt.Fprintf(m, "%q %d %q", user, until, f[1])
			return m.Sum(nil), nil
		}
	}
	return nil, fmt.Errorf("%q has no password", user)
}

// New makes a pass for a user whose password was right.
func (p Passes) New(user string, valid time.Duration) (string, error) {
	until := time.Now().Add(valid).Unix()
	sum, err := p.sum(user, until)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(until, 10) + "." + base64.RawURLEncoding.EncodeToString(sum), nil
}

// Check fails if the pass is not for this user, too old, or not ours.
func (p Passes) Check(user, pass string) error {
	at, code, _ := strings.Cut(pass, ".")
	until, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return errors.New("not a pass")
	}
	got, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		return errors.New("not a pass")
	}
	want, err := p.sum(user, until)
	if err != nil {
		return err
	}
	if !hmac.Equal(got, want) {
		return errors.New("the pass is not valid")
	}
	if time.Now().Unix() >= until {
		return errors.New("the pass is too old")
	}
	return nil
}
