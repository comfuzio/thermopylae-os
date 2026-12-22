package netd

import (
	"os"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// The settings file carries the secrets of alert channels, so that they work
// again after an import; the configuration shown elsewhere does not.
func TestSettingsCarryAlertSecrets(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	const token, password = "123456:AAbbCCddEEffGGhhIIjjKKll", "mail-pass-1"
	c.Alerts.Channels = append(c.Alerts.Channels,
		config.AlertChannel{Name: "phone", Type: "telegram", Token: token, Chat: "-1001", Events: c.Alerts.Channels[0].Events},
		config.AlertChannel{Name: "mail", Type: "email", Server: "smtp.example.com", User: "router", Password: password, From: "gate@example.com", To: []string{"a@example.com"}, Events: c.Alerts.Channels[0].Events})
	s := store.Store{Dir: t.TempDir()}
	n, err := s.Write(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetConfirmed(n); err != nil {
		t.Fatal(err)
	}
	f, err := Export(s, "correct-horse-42")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(f), token) || strings.Contains(string(f), password) {
		t.Fatal("the secrets are in the file as they are")
	}
	o, err := OpenSettings(f, "correct-horse-42")
	if err != nil {
		t.Fatal(err)
	}
	back, err := config.Parse(o.Config)
	if err != nil {
		t.Fatal(err)
	}
	if back.AlertChannel("phone").Token != token || back.AlertChannel("mail").Password != password || back.AlertChannel("team").URL != c.AlertChannel("team").URL {
		t.Errorf("secrets lost: %+v %+v", back.AlertChannel("phone"), back.AlertChannel("mail"))
	}
	shown := string(back.WithoutSecrets().JSON())
	if strings.Contains(shown, token) || strings.Contains(shown, password) {
		t.Error("shown with its secrets")
	}
}
