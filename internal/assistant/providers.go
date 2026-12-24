// Package assistant is the optional AI assistant: it explains the router and
// proposes changes, which a person reviews and applies like any other change.
// It is off until the owner turns it on with a provider and their own key.
//
// Two processes share the work. thermo-assistant (this file and assistant.go)
// keeps the key and is the only one that talks to the provider; it never sees
// the configuration's secrets, because it only gets what the web interface's
// process built and the owner saw. That process (summary.go and answer.go, used
// by package api) builds the summary and checks what comes back.
// SPDX-License-Identifier: AGPL-3.0-or-later
package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Provider is a service that answers. Each one has its own HTTP API.
type Provider struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	EU    bool   `json:"eu"`              // the data stays in the EU
	Local bool   `json:"local,omitempty"` // a model on your own computer: the owner gives its address
	Model string `json:"model,omitempty"` // a suggestion; the owner can pick another
	Key   bool   `json:"key"`             // it needs a key
	Where string `json:"where"`           // where to get a key, or how to start one
	kind  string // anthropic, openai (chat completions), gemini
	base  string
}

// Providers in the order the web interface offers them: those that keep the
// data in the EU first.
var Providers = []Provider{
	{ID: "mistral", Name: "Mistral", EU: true, Model: "mistral-large-latest", Key: true, Where: "https://console.mistral.ai/api-keys", kind: "openai", base: "https://api.mistral.ai/v1"},
	{ID: "local", Name: "Your own model", EU: true, Local: true, Where: "Ollama or LM Studio on a computer in your network, with its OpenAI-compatible API", kind: "openai"},
	{ID: "anthropic", Name: "Anthropic (Claude)", Model: "claude-sonnet-5-6", Key: true, Where: "https://platform.claude.com/settings/keys", kind: "anthropic", base: "https://api.anthropic.com/v1"},
	{ID: "openai", Name: "OpenAI", Key: true, Where: "https://platform.openai.com/api-keys", kind: "openai", base: "https://api.openai.com/v1"},
	{ID: "gemini", Name: "Google Gemini", Model: "gemini-flash-latest", Key: true, Where: "https://aistudio.google.com/apikey", kind: "gemini", base: "https://generativelanguage.googleapis.com/v1beta"},
}

// Find returns the provider with this ID, or nil.
func Find(id string) *Provider {
	i := slices.IndexFunc(Providers, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &Providers[i]
}

var (
	modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)
	keyRe   = regexp.MustCompile(`^[\x21-\x7e]{8,512}$`) // printable, no spaces
)

// CheckModel says what is wrong with a model name. It ends up in a URL path.
func CheckModel(m string) error {
	if !modelRe.MatchString(m) || strings.Contains(m, "..") || strings.Contains(m, "//") {
		return errors.New("the model's name may only have letters, digits and . _ : / @ -")
	}
	return nil
}

// CheckKey says what is wrong with a key.
func CheckKey(k string) error {
	if !keyRe.MatchString(k) {
		return errors.New("this does not look like a key: it has 8 to 512 characters, and no spaces")
	}
	return nil
}

// CheckURL cleans the address of your own model's API, such as
// http://192.168.1.20:11434/v1.
func CheckURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("the address must look like http://192.168.1.20:11434/v1, without a name and password in it")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Outgoing is one request, exactly as it is sent. Shown has the headers as the
// owner sees them: the key is replaced.
type Outgoing struct {
	Method string            `json:"method"`
	URL    string            `json:"url"`
	Header map[string]string `json:"header"`
	Body   string            `json:"body"` // the bytes that are sent
	key    string
	header map[string]string // the real ones
}

const shownKey = "(your key)"

func (p *Provider) endpoint(base string) string {
	if p.Local {
		return base
	}
	return p.base
}

// request builds a question with its instructions.
func (p *Provider) request(base, model, key, system, user string) (*Outgoing, error) {
	var (
		u    string
		body any
		h    = map[string]string{"Content-Type": "application/json"}
	)
	switch p.kind {
	case "anthropic":
		u = p.endpoint(base) + "/messages"
		h["x-api-key"], h["anthropic-version"] = key, "2023-06-01"
		body = map[string]any{"model": model, "max_tokens": 16000, "system": system,
			"messages": []map[string]string{{"role": "user", "content": user}}}
	case "gemini":
		u = p.endpoint(base) + "/models/" + strings.TrimPrefix(model, "models/") + ":generateContent"
		h["x-goog-api-key"] = key
		body = map[string]any{"systemInstruction": map[string]any{"parts": []map[string]string{{"text": system}}},
			"contents": []map[string]any{{"role": "user", "parts": []map[string]string{{"text": user}}}}}
	default: // the chat completions that OpenAI made and others copied
		u = p.endpoint(base) + "/chat/completions"
		if key != "" {
			h["Authorization"] = "Bearer " + key
		}
		body = map[string]any{"model": model, "stream": false,
			"messages": []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}}}
	}
	b, err := Marshal(body)
	if err != nil {
		return nil, err
	}
	return finish("POST", u, key, h, string(b)), nil
}

// models builds the question for the list of models.
func (p *Provider) models(base, key string) *Outgoing {
	h := map[string]string{}
	u := p.endpoint(base) + "/models"
	switch p.kind {
	case "anthropic":
		h["x-api-key"], h["anthropic-version"] = key, "2023-06-01"
		u += "?limit=100"
	case "gemini":
		h["x-goog-api-key"] = key
		u += "?pageSize=1000"
	default:
		if key != "" {
			h["Authorization"] = "Bearer " + key
		}
	}
	return finish("GET", u, key, h, "")
}

func finish(method, u, key string, h map[string]string, body string) *Outgoing {
	o := &Outgoing{Method: method, URL: u, Body: body, key: key, header: h, Header: map[string]string{}}
	for k, v := range h {
		if key != "" {
			v = strings.ReplaceAll(v, key, shownKey)
		}
		o.Header[k] = v
	}
	return o
}

// text takes the answer's words out of what the provider sent back.
func (p *Provider) text(b []byte) (string, error) {
	var (
		out []string
		err error
	)
	switch p.kind {
	case "anthropic":
		var a struct {
			Content []struct {
				Type, Text string
			} `json:"content"`
			StopReason string `json:"stop_reason"`
		}
		if err = json.Unmarshal(b, &a); err == nil {
			for _, c := range a.Content {
				if c.Type == "text" {
					out = append(out, c.Text)
				}
			}
			if a.StopReason == "max_tokens" {
				out = append(out, "\n\n(The answer was cut off: it was too long.)")
			}
		}
	case "gemini":
		var a struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string `json:"text"`
						Thought bool   `json:"thought"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
		}
		if err = json.Unmarshal(b, &a); err == nil && len(a.Candidates) > 0 {
			for _, part := range a.Candidates[0].Content.Parts {
				if !part.Thought {
					out = append(out, part.Text)
				}
			}
			if a.Candidates[0].FinishReason == "MAX_TOKENS" {
				out = append(out, "\n\n(The answer was cut off: it was too long.)")
			}
		}
	default:
		var a struct {
			Choices []struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err = json.Unmarshal(b, &a); err == nil && len(a.Choices) > 0 {
			out = append(out, content(a.Choices[0].Message.Content))
			if a.Choices[0].FinishReason == "length" {
				out = append(out, "\n\n(The answer was cut off: it was too long.)")
			}
		}
	}
	t := strings.TrimSpace(strings.Join(out, ""))
	if err != nil || t == "" {
		return "", errors.New("the answer had no text in it")
	}
	return t, nil
}

// content is a string, or (Mistral) a list of parts.
func content(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var out []string
	for _, x := range parts {
		if x.Type == "text" {
			out = append(out, x.Text)
		}
	}
	return strings.Join(out, "")
}

// modelList reads the list of models.
func (p *Provider) modelList(b []byte) ([]string, error) {
	var a struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, errors.New("the list of models could not be read")
	}
	var out []string
	for _, m := range a.Data {
		out = append(out, m.ID)
	}
	for _, m := range a.Models {
		if slices.Contains(m.Methods, "generateContent") {
			out = append(out, strings.TrimPrefix(m.Name, "models/"))
		}
	}
	out = slices.DeleteFunc(out, func(m string) bool { return CheckModel(m) != nil })
	slices.Sort(out)
	return slices.Compact(out), nil
}

// problem reads the provider's own words from an error answer.
func problem(status int, b []byte) string {
	var a struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	json.Unmarshal(b, &a)
	var e struct {
		Message string `json:"message"`
	}
	text := a.Message
	if json.Unmarshal(a.Error, &e) == nil && e.Message != "" {
		text = e.Message
	} else if s := ""; json.Unmarshal(a.Error, &s) == nil && s != "" {
		text = s
	} else if s := ""; json.Unmarshal(a.Detail, &s) == nil && s != "" {
		text = s
	}
	text = Clean(text, 300)
	switch {
	case status == 401 || status == 403:
		return fmt.Sprintf("the provider did not accept the key (%d). %s", status, text)
	case status == 429:
		return "the provider says: too many questions, or no credit left. " + text
	case text == "":
		return fmt.Sprintf("the provider answered with an error (%d)", status)
	}
	return fmt.Sprintf("the provider says (%d): %s", status, text)
}

// atHome tells whether the address of "your own model" is in your own network.
// Nobody checks a name with dots, so the page does not promise anything for it.
func atHome(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if a, err := netip.ParseAddr(u.Hostname()); err == nil {
		return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
	}
	h := strings.ToLower(u.Hostname())
	return !strings.Contains(h, ".") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".home.arpa")
}
