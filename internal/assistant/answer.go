package assistant

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// Proposal is a change that the assistant suggests. It is never applied by
// itself: the web interface shows it for review like any change of the owner's.
type Proposal struct {
	Title       string          `json:"title"`
	Explanation string          `json:"explanation"`
	Config      json.RawMessage `json:"config,omitempty"`
	Gen         int             `json:"gen"`               // the configuration it starts from
	Problem     string          `json:"problem,omitempty"` // why the router would refuse it
}

// Answer is what the owner reads.
type Answer struct {
	Text     string    `json:"text"`
	Proposal *Proposal `json:"proposal,omitempty"`
}

var fence = regexp.MustCompile("(?s)```[a-zA-Z]*[ \\t]*\\n(.*?)\\n?```")

// Read splits a reply into its words and the proposal in it, if there is one.
// The last block with a configuration counts.
func Read(reply string) *Answer {
	a := &Answer{Text: strings.TrimSpace(reply)}
	blocks := fence.FindAllStringSubmatchIndex(reply, -1)
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		var p struct {
			Title       string          `json:"title"`
			Explanation string          `json:"explanation"`
			Config      json.RawMessage `json:"config"`
		}
		d := json.NewDecoder(strings.NewReader(reply[b[2]:b[3]]))
		if d.Decode(&p) != nil || !bytes.HasPrefix(bytes.TrimSpace(p.Config), []byte("{")) {
			continue
		}
		a.Text = strings.TrimSpace(reply[:b[0]] + reply[b[1]:])
		a.Proposal = &Proposal{Title: Clean(p.Title, 120), Explanation: Clean(p.Explanation, 1200), Config: p.Config}
		if a.Proposal.Title == "" {
			a.Proposal.Title = "A change"
		}
		break
	}
	if r := []rune(a.Text); len(r) > 20000 {
		a.Text = string(r[:20000]) + "…"
	}
	return a
}
