// Package backup keeps a router's settings in a file of their own, encrypted
// with a password, so that they can go back onto the router after a reinstall,
// or onto another one. The file holds the configuration with its secrets: WAN
// passwords, VPN keys, and the webhooks, bot tokens and mail passwords of alert
// channels. Without the password it is useless. Browsers that signed up for
// notifications are not in it: they sign up again on the new router.
//
// AES-256-GCM, with a key from PBKDF2-SHA256; the header is authenticated too,
// so nobody can change what the file says about itself.
package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

const (
	Kind       = "thermopylae-os settings"
	MinLength  = 10
	iterations = 600_000 // OWASP's advice for PBKDF2-SHA256, 2023
	maxFile    = 4 << 20
)

// Header is what anyone can read in the file, and nobody can change unnoticed.
type Header struct {
	Kind       string    `json:"kind"`
	Version    int       `json:"version"`
	Made       time.Time `json:"made"`
	Router     string    `json:"router"` // its hostname
	System     string    `json:"system"` // the version of thermopylae-os that made it
	Gen        int       `json:"gen"`    // the configuration's number on that router
	KDF        string    `json:"kdf"`    // pbkdf2-sha256
	Iterations int       `json:"iterations"`
	Salt       []byte    `json:"salt"`
	Cipher     string    `json:"cipher"` // aes-256-gcm
	Nonce      []byte    `json:"nonce"`
}

type file struct {
	Header
	Data []byte `json:"data"`
}

var (
	ErrPassword = errors.New("the password is wrong, or the file was changed")
	ErrFormat   = errors.New("this is not a settings file of thermopylae-os")
)

// CheckPassword tells what is wrong with a new password.
func CheckPassword(p string) error {
	if utf8.RuneCountInString(p) < MinLength {
		return fmt.Errorf("the password needs at least %d characters", MinLength)
	}
	return nil
}

func key(password string, h Header) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, h.Salt, h.Iterations, 32)
}

func aead(k []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Seal encrypts a configuration. h needs Made, Router, System and Gen.
func Seal(config []byte, password string, h Header) ([]byte, error) {
	if err := CheckPassword(password); err != nil {
		return nil, err
	}
	h.Kind, h.Version, h.KDF, h.Iterations, h.Cipher = Kind, 1, "pbkdf2-sha256", iterations, "aes-256-gcm"
	h.Salt, h.Nonce = make([]byte, 16), make([]byte, 12)
	rand.Read(h.Salt)
	rand.Read(h.Nonce)
	k, err := key(password, h)
	if err != nil {
		return nil, err
	}
	a, err := aead(k)
	if err != nil {
		return nil, err
	}
	ad, _ := json.Marshal(h)
	out, err := json.MarshalIndent(file{h, a.Seal(nil, h.Nonce, config, ad)}, "", "  ")
	return append(out, '\n'), err
}

// Read tells what a file says about itself, without the password.
func Read(data []byte) (Header, error) {
	var f file
	if len(data) > maxFile || json.Unmarshal(data, &f) != nil || f.Kind != Kind {
		return Header{}, ErrFormat
	}
	if f.Version != 1 || f.KDF != "pbkdf2-sha256" || f.Cipher != "aes-256-gcm" || len(f.Nonce) != 12 || len(f.Salt) < 16 {
		return Header{}, fmt.Errorf("this settings file is of a newer kind than this router knows: please update the router first")
	}
	if f.Iterations < 100_000 || f.Iterations > 10_000_000 {
		return Header{}, ErrFormat
	}
	return f.Header, nil
}

// Open decrypts a file and returns the configuration in it.
func Open(data []byte, password string) ([]byte, Header, error) {
	h, err := Read(data)
	if err != nil {
		return nil, h, err
	}
	var f file
	json.Unmarshal(data, &f)
	k, err := key(password, h)
	if err != nil {
		return nil, h, err
	}
	a, err := aead(k)
	if err != nil {
		return nil, h, err
	}
	ad, _ := json.Marshal(h)
	plain, err := a.Open(nil, h.Nonce, f.Data, ad)
	if err != nil {
		return nil, h, ErrPassword
	}
	return plain, h, nil
}
