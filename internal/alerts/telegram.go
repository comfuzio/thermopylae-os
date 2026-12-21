package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

// TelegramAPI is where bots are reached. Tests point it elsewhere.
const TelegramAPI = "https://api.telegram.org"

// Telegram sends as a bot to one chat.
type Telegram struct {
	Token  string
	Chat   string
	API    string // TelegramAPI if empty
	Client *http.Client
}

var (
	tokenRe = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
	chatRe  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// CheckTelegram says whether a token and a chat can be right.
func CheckTelegram(token, chat string) error {
	if !tokenRe.MatchString(token) {
		return fmt.Errorf("the bot token looks like 123456789:AA… as BotFather gave it")
	}
	if !chatRe.MatchString(chat) {
		return fmt.Errorf("the chat is a number, like -1001234567890, or a channel's @name")
	}
	return nil
}

const telegramLimit = 4096

// Send writes one message. It goes as plain text, so nothing needs escaping
// and no link gets a preview.
func (t Telegram) Send(ctx context.Context, text string) error {
	api := t.API
	if api == "" {
		api = TelegramAPI
	}
	body, _ := json.Marshal(map[string]any{
		"chat_id":              t.Chat,
		"text":                 cut(text, telegramLimit),
		"link_preview_options": map[string]any{"is_disabled": true},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api+"/bot"+t.Token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return &Refused{Text: "the bot token cannot be part of an address"}
	}
	req.Header.Set("Content-Type", "application/json")
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	r, err := c.Do(req)
	if err != nil {
		return &Temporary{Err: fmt.Errorf("cannot reach Telegram: %v", withoutURL(err))}
	}
	defer r.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	var v struct {
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	json.Unmarshal(reply, &v)
	if v.Description == "" {
		v.Description = r.Status
	}
	switch {
	case r.StatusCode >= 200 && r.StatusCode < 300:
		return nil
	case r.StatusCode == http.StatusTooManyRequests:
		return &Temporary{Err: errors.New("Telegram asks to wait"), After: time.Duration(v.Parameters.RetryAfter) * time.Second}
	case r.StatusCode >= 500:
		return &Temporary{Err: fmt.Errorf("Telegram answered %s", r.Status)}
	}
	return &Refused{Status: r.StatusCode, Text: v.Description}
}

// withoutURL drops the address from an error of the HTTP client: for
// Telegram it holds the token.
func withoutURL(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
