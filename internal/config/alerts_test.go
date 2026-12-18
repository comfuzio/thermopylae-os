package config

import (
	"os"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
)

func TestAlertSecrets(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	const hook = "https://discord.com/api/webhooks/1/example"
	shown := string(c.WithoutSecrets().JSON())
	if strings.Contains(shown, hook) || !strings.Contains(shown, `"url": "hidden"`) {
		t.Fatalf("the webhook must not be shown:\n%s", shown)
	}
	if c.AlertChannel("team").URL != hook {
		t.Fatal("hiding must not change the original")
	}
	back, err := ParseWith([]byte(shown), c)
	if err != nil {
		t.Fatal(err)
	}
	if back.AlertChannel("team").URL != hook {
		t.Errorf("a shown and reapplied configuration lost its webhook")
	}
	// A new channel cannot borrow another channel's webhook.
	renamed := strings.Replace(shown, `"name": "team"`, `"name": "other"`, 1)
	if _, err := ParseWith([]byte(renamed), c); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Errorf("a renamed channel kept a hidden webhook: %v", err)
	}
}

func TestAlertWants(t *testing.T) {
	a := AlertChannel{Events: []alerts.Kind{alerts.WANDown}}
	if !a.Wants(alerts.WANDown) || a.Wants(alerts.VPNDown) || !a.Wants(alerts.Test) {
		t.Error("Wants is wrong")
	}
}
