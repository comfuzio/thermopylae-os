package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func down(subject string, min int) Alert {
	return Alert{Time: at(min), Kind: WANDown, Subject: subject, Level: "warning", Text: "internet connection " + subject + " is down"}
}

func up(subject string, min int) Alert {
	return Alert{Time: at(min), Kind: WANUp, Subject: subject, Level: "info", Text: "internet connection " + subject + " is up"}
}

func TestFirstGoesOutAtOnceRepeatsAreCombined(t *testing.T) {
	var th Throttle
	if m := th.Offer(down("wan1", 0), at(0)); len(m) != 1 || len(m[0].Alerts) != 1 {
		t.Fatalf("the first alert should go out at once: %v", m)
	}
	// A flapping line: down and up share one window.
	for i, a := range []Alert{up("wan1", 1), down("wan1", 2), up("wan1", 3), down("wan1", 4), up("wan1", 9)} {
		if m := th.Offer(a, a.Time); m != nil {
			t.Fatalf("repeat %d went out on its own: %v", i, m)
		}
	}
	// Another line is not held by wan1's window.
	if m := th.Offer(down("wan2", 5), at(5)); len(m) != 1 {
		t.Fatalf("wan2 should go out at once: %v", m)
	}
	if m := th.Tick(at(9)); m != nil {
		t.Fatalf("the window is still open: %v", m)
	}
	m := th.Tick(at(10))
	if len(m) != 1 || len(m[0].Alerts) != 5 {
		t.Fatalf("want one summary of 5, got %v", m)
	}
	m[0].Router = "gate"
	text := m[0].Text(false)
	t.Log(text)
	for _, want := range []string{"gate: the internet connection wan1 went up or down 5 times between 14:01 and 14:09", "The last: internet connection wan1 is up"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary misses %q", want)
		}
	}
	// After the window, the next one goes out at once again.
	if m := th.Offer(down("wan1", 11), at(11)); len(m) != 1 {
		t.Fatalf("a new window should start: %v", m)
	}
}

func TestHourlyLimit(t *testing.T) {
	var th Throttle
	var out []Message
	for i := range 30 {
		a := down("wan"+string(rune('a'+i)), 0) // all different subjects: no combining
		out = append(out, th.Offer(a, at(0).Add(time.Duration(i)*time.Second))...)
	}
	if len(out) != PerHour {
		t.Fatalf("want %d messages in the hour, got %d", PerHour, len(out))
	}
	notice := out[PerHour-1]
	if len(notice.Alerts) != 0 || notice.Held != 1 {
		t.Fatalf("the last message of the hour should say one more is waiting: %+v", notice)
	}
	// An hour later the channel opens again, and says how many waited.
	m := th.Offer(down("wanx", 61), at(61))
	if len(m) != 1 || m[0].Held != 10 {
		t.Fatalf("want the next message to carry the 10 held back, got %+v", m)
	}
	if !strings.Contains(m[0].Text(false), "10 more alerts were held back") {
		t.Errorf("text: %q", m[0].Text(false))
	}
}

func TestTestAlertsAreNeverHeld(t *testing.T) {
	var th Throttle
	for i := range PerHour + 5 {
		th.Offer(down("wan"+string(rune('a'+i)), 0), at(0))
	}
	m := th.Offer(Alert{Kind: Test, Text: "a test"}, at(0))
	if len(m) != 1 || m[0].Alerts[0].Kind != Test {
		t.Fatalf("a test must go out whatever the limit: %v", m)
	}
}

func TestDetailsOnlyWhenAllowed(t *testing.T) {
	m := Message{Router: "gate", Alerts: []Alert{{Text: "internet connection wan1 is down", Details: "address 192.0.2.7"}}}
	if got := m.Text(false); got != "gate: internet connection wan1 is down" {
		t.Errorf("without details: %q", got)
	}
	if got := m.Text(true); got != "gate: internet connection wan1 is down (address 192.0.2.7)" {
		t.Errorf("with details: %q", got)
	}
}

func TestRetry(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 7: 30 * time.Minute, 20: 30 * time.Minute} {
		if got := Retry(attempt, 0); got != want {
			t.Errorf("attempt %d: %v, want %v", attempt, got, want)
		}
	}
	if got := Retry(1, 1); got != 36*time.Second {
		t.Errorf("full jitter adds a fifth: %v", got)
	}
}

func TestKinds(t *testing.T) {
	if !Known(WANDown) || Known(Test) || Known("wan.sideways") {
		t.Error("Known is wrong")
	}
}

// discordServer answers like Discord, and keeps what it was sent.
func discordServer(t *testing.T, status int, reply string, got *map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if got != nil {
			json.Unmarshal(b, got)
		}
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
}

func TestDiscord(t *testing.T) {
	var got map[string]any
	s := discordServer(t, 204, "", &got)
	defer s.Close()
	err := Discord{URL: s.URL}.Send(context.Background(), "gate: device *pc* says @everyone <@123> [x](http://e.vil) \\")
	if err != nil {
		t.Fatal(err)
	}
	if c := got["content"]; c != `gate\: device \*pc\* says \@everyone \<\@123\> \[x\]\(http\://e.vil\) \\` {
		t.Errorf("content not escaped: %q", c)
	}
	if m, _ := got["allowed_mentions"].(map[string]any); m == nil || len(m["parse"].([]any)) != 0 {
		t.Errorf("mentions must be off: %v", got["allowed_mentions"])
	}

	long := strings.Repeat("é", 2500)
	if err := (Discord{URL: s.URL}).Send(context.Background(), long); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(got["content"].(string))); n != discordLimit {
		t.Errorf("long text: %d characters, want %d", n, discordLimit)
	}
}

func TestDiscordAnswers(t *testing.T) {
	for _, c := range []struct {
		status int
		reply  string
		check  func(error) bool
	}{
		{429, `{"message": "You are being rate limited.", "retry_after": 1.5}`, func(e error) bool {
			var x *Temporary
			return errors.As(e, &x) && x.After == 1500*time.Millisecond
		}},
		{502, "bad gateway", func(e error) bool { var x *Temporary; return errors.As(e, &x) }},
		{404, `{"message": "Unknown Webhook", "code": 10015}`, func(e error) bool {
			var x *Refused
			return errors.As(e, &x) && x.Status == 404 && x.Text == "Unknown Webhook"
		}},
		{401, "nope", func(e error) bool { var x *Refused; return errors.As(e, &x) && x.Text == "401 Unauthorized" }},
	} {
		s := discordServer(t, c.status, c.reply, nil)
		err := Discord{URL: s.URL}.Send(context.Background(), "x")
		s.Close()
		if !c.check(err) {
			t.Errorf("status %d: got %#v", c.status, err)
		}
	}
	// No server at all: try again later.
	var x *Temporary
	if err := (Discord{URL: "http://127.0.0.1:1"}).Send(context.Background(), "x"); !errors.As(err, &x) {
		t.Errorf("no connection should be temporary: %v", err)
	}
}

func TestCheckWebhook(t *testing.T) {
	for u, ok := range map[string]bool{
		"https://discord.com/api/webhooks/1/abc": true,
		"http://discord.com/api/webhooks/1/abc":  false, // the URL is the secret: never in clear text
		"discord.com/api/webhooks/1/abc":         false,
		"":                                       false,
	} {
		if (CheckWebhook(u) == nil) != ok {
			t.Errorf("%q: want ok=%v", u, ok)
		}
	}
}
