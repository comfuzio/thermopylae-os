package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Temporary is a failure worth trying again: no connection, a server error,
// or the service asking us to slow down.
type Temporary struct {
	Err   error
	After time.Duration // if the service said how long to wait
}

func (e *Temporary) Error() string { return e.Err.Error() }
func (e *Temporary) Unwrap() error { return e.Err }

// Refused is a failure that trying again will not fix: a wrong or deleted
// webhook, a bad token. The channel stops until someone changes it.
type Refused struct {
	Status int
	Text   string
}

func (e *Refused) Error() string { return fmt.Sprintf("refused with %d: %s", e.Status, e.Text) }

// Discord posts to a channel webhook.
type Discord struct {
	URL    string
	Client *http.Client
}

// CheckWebhook says whether a URL can be a webhook: HTTPS only, since the URL
// itself is the secret.
func CheckWebhook(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Host == "" {
		return fmt.Errorf("a webhook must be an https:// address")
	}
	return nil
}

const discordLimit = 2000

// Send posts one message. Its text is escaped, so that names show as written
// and nothing in them can mention anyone.
func (d Discord) Send(ctx context.Context, text string) error {
	body, _ := json.Marshal(map[string]any{
		"content": cut(escapeDiscord(text), discordLimit),
		// Nobody is pinged, whatever the text holds: no @everyone, users or roles.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return &Refused{Text: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	c := d.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	r, err := c.Do(req)
	if err != nil {
		return &Temporary{Err: err}
	}
	defer r.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	switch {
	case r.StatusCode >= 200 && r.StatusCode < 300:
		return nil
	case r.StatusCode == http.StatusTooManyRequests:
		return &Temporary{Err: fmt.Errorf("Discord asks to wait"), After: retryAfter(r, reply)}
	case r.StatusCode >= 500:
		return &Temporary{Err: fmt.Errorf("Discord answered %s", r.Status)}
	}
	var e struct{ Message string }
	if json.Unmarshal(reply, &e) != nil || e.Message == "" {
		e.Message = r.Status
	}
	return &Refused{Status: r.StatusCode, Text: e.Message}
}

// retryAfter reads how long Discord wants us to wait: the JSON field, in
// seconds with a fraction, or the header.
func retryAfter(r *http.Response, body []byte) time.Duration {
	var v struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &v) == nil && v.RetryAfter > 0 {
		return time.Duration(v.RetryAfter * float64(time.Second))
	}
	if s, err := strconv.ParseFloat(r.Header.Get("Retry-After"), 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	return 0
}

// escapeDiscord makes text show as written: Discord's Markdown characters get
// a backslash.
func escapeDiscord(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\*_~`|>#-[]()<@:", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cut shortens to at most n characters, the way Discord counts them.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}
