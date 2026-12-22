package netd

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/backup"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// Export seals the confirmed configuration, with its secrets, in a settings
// file. A change that waits for confirmation is not in it.
func Export(s store.Store, password string) ([]byte, error) {
	n := s.Confirmed()
	if n == 0 {
		return nil, &rpc.Error{Text: "this router is not set up yet", Code: 409}
	}
	c, _, err := s.Load(n)
	if err != nil {
		return nil, err
	}
	f, err := backup.Seal(c.JSON(), password, backup.Header{Made: time.Now().UTC(), Router: c.Hostname, System: osVersion(), Gen: n})
	if err != nil && backup.CheckPassword(password) != nil {
		return nil, &rpc.Error{Text: err.Error(), Code: 400}
	}
	return f, err
}

// Opened is a settings file, decrypted.
type Opened struct {
	Header backup.Header   `json:"header"`
	Config json.RawMessage `json:"config"`
}

// OpenSettings decrypts a settings file. Nothing changes on the router.
func OpenSettings(data []byte, password string) (*Opened, error) {
	c, h, err := backup.Open(data, password)
	if errors.Is(err, backup.ErrPassword) {
		return nil, &rpc.Error{Text: err.Error(), Code: 403}
	}
	if err != nil {
		return nil, &rpc.Error{Text: err.Error(), Code: 400}
	}
	h.Salt, h.Nonce = nil, nil
	return &Opened{h, c}, nil
}

// SettingsRequest is what the web interface sends.
type SettingsRequest struct {
	Password string `json:"password"`
	File     string `json:"file,omitempty"`
}
