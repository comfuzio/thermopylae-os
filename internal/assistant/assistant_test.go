package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// A pretend provider: never a real one, never a real key.
const fakeKey = "test-key-0123456789abcdef"

type fake struct {
	t      *testing.T
	mu     sync.Mutex
	method string
	path   string
	header http.Header
	body   []byte
	status int
	answer string
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.method, f.path, f.header, f.body = r.Method, r.URL.RequestURI(), r.Header.Clone(), b
	status, answer := f.status, f.answer
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, answer)
}

const proposal = "Sure.\n```json\n{\"title\": \"Let IoT reach the printer\", \"explanation\": \"One rule.\", \"config\": {\"hostname\": \"x\"}}\n```"

// Each provider's answer, in its own format.
func answers(text string) map[string]string {
	q, _ := json.Marshal(text)
	return map[string]string{
		"anthropic": `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":` + string(q) + `}],"stop_reason":"end_turn"}`,
		"gemini":    `{"candidates":[{"content":{"role":"model","parts":[{"text":"thinking","thought":true},{"text":` + string(q) + `}]},"finishReason":"STOP"}]}`,
		"openai":    `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":` + string(q) + `},"finish_reason":"stop"}]}`,
		"mistral":   `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":[{"type":"text","text":` + string(q) + `}]},"finish_reason":"stop"}]}`,
		"local":     `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":` + string(q) + `},"finish_reason":"stop"}]}`,
	}
}

var modelLists = map[string]string{
	"anthropic": `{"data":[{"id":"claude-b","type":"model"},{"id":"claude-a","type":"model"}],"has_more":false}`,
	"gemini":    `{"models":[{"name":"models/gemini-b","supportedGenerationMethods":["generateContent"]},{"name":"models/embed","supportedGenerationMethods":["embedContent"]}]}`,
	"openai":    `{"object":"list","data":[{"id":"gpt-b"},{"id":"gpt-a"}]}`,
	"mistral":   `{"object":"list","data":[{"id":"mistral-b"},{"id":"mistral-b"}]}`,
	"local":     `{"object":"list","data":[{"id":"llama3.1:8b"}]}`,
}

func daemon(t *testing.T, f *fake) *Daemon {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	d := New(t.TempDir())
	d.Base = map[string]string{}
	for _, p := range Providers {
		d.Base[p.ID] = srv.URL + "/v1"
	}
	return d
}

// logs catches what the daemon writes to the journal.
func logs(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &b
}

func TestEachProvider(t *testing.T) {
	for _, p := range Providers {
		t.Run(p.ID, func(t *testing.T) {
			journal := logs(t)
			f := &fake{t: t, status: 200, answer: answers(proposal)[p.ID]}
			d := daemon(t, f)
			srvURL := d.Base[p.ID]
			c := Change{On: true, Provider: p.ID, Model: "some-model", Key: fakeKey}
			if p.Local {
				c.URL = srvURL + "/"
				c.Key = ""
				delete(d.Base, p.ID) // your own model is where the owner says
			}
			if _, err := d.Change(c); err != nil {
				t.Fatal(err)
			}

			f.answer = modelLists[p.ID]
			l, err := d.Models(context.Background())
			if err != nil || len(l) == 0 || f.method != "GET" {
				t.Fatalf("models: %v %v", l, err)
			}
			t.Log(l)

			pv, err := d.Preview(Question{Text: "Let the IoT network reach the printer", Context: json.RawMessage(`{"configuration":{"hostname":"gate"}}`)})
			if err != nil {
				t.Fatal(err)
			}
			if f.body = nil; f.method != "GET" {
				t.Error("a preview sent something")
			}
			shown, _ := json.Marshal(pv)
			if strings.Contains(string(shown), fakeKey) {
				t.Error("the preview shows the key")
			}
			if !p.Local && !strings.Contains(string(shown), shownKey) {
				t.Error("the preview does not say where the key goes")
			}

			f.answer = answers(proposal)[p.ID]
			r, err := d.Send(context.Background(), pv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if string(f.body) != pv.Request.Body || f.method != pv.Request.Method || srvURL+strings.TrimPrefix(f.path, "/v1") != pv.Request.URL {
				t.Errorf("what was sent is not what was shown:\n%s %s\n%s %s", f.method, f.path, pv.Request.Method, pv.Request.URL)
			}
			var body map[string]any
			json.Unmarshal(f.body, &body)
			switch p.kind {
			case "anthropic":
				if f.header.Get("x-api-key") != fakeKey || f.header.Get("anthropic-version") != "2023-06-01" || f.path != "/v1/messages" || body["model"] != "some-model" || body["system"] == nil {
					t.Errorf("not the Messages API: %s %v", f.path, f.header)
				}
			case "gemini":
				if f.header.Get("x-goog-api-key") != fakeKey || f.path != "/v1/models/some-model:generateContent" || body["systemInstruction"] == nil || strings.Contains(f.path, fakeKey) {
					t.Errorf("not the Gemini API: %s %v", f.path, f.header)
				}
			default:
				want := "Bearer " + fakeKey
				if p.Local {
					want = ""
				}
				if f.header.Get("Authorization") != want || f.path != "/v1/chat/completions" || body["model"] != "some-model" {
					t.Errorf("not chat completions: %s %v", f.path, f.header)
				}
			}
			if !strings.Contains(pv.Request.Body, "Let the IoT network reach the printer") || !strings.Contains(pv.Request.Body, "gate") || !strings.Contains(pv.Request.Body, "Configuration reference") {
				t.Error("the question, the summary or the reference is missing")
			}
			a := Read(r.Text)
			if a.Text != "Sure." || a.Proposal == nil || a.Proposal.Title != "Let IoT reach the printer" || string(a.Proposal.Config) != `{"hostname": "x"}` {
				t.Errorf("%q: %+v", r.Text, a.Proposal)
			}
			if _, err := d.Send(context.Background(), pv.ID); !gone(err) {
				t.Error("a question was sent twice:", err)
			}
			if strings.Contains(journal.String(), fakeKey) || strings.Contains(journal.String(), "printer") {
				t.Error("the journal has the key or the question:\n" + journal.String())
			}
		})
	}
}

func gone(err error) bool {
	var e *rpc.Error
	return errors.As(err, &e) && e.Code == 410
}

func TestProviderErrors(t *testing.T) {
	journal := logs(t)
	f := &fake{t: t, status: 401, answer: `{"error":{"message":"Incorrect API key provided: ` + fakeKey + `"}}`}
	d := daemon(t, f)
	d.Change(Change{On: true, Provider: "openai", Model: "m", Key: fakeKey})
	pv, err := d.Preview(Question{Text: "hello", Context: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Send(context.Background(), pv.ID)
	if err == nil || strings.Contains(err.Error(), fakeKey) || !strings.Contains(err.Error(), "did not accept the key") {
		t.Errorf("%v", err)
	}
	f.status, f.answer = 200, `{"choices":[]}`
	pv, _ = d.Preview(Question{Text: "hello", Context: json.RawMessage(`{}`)})
	if _, err := d.Send(context.Background(), pv.ID); err == nil {
		t.Error("an empty answer was taken")
	}
	f.status, f.answer = 429, `{"message":"Requests rate limit exceeded"}`
	pv, _ = d.Preview(Question{Text: "hello", Context: json.RawMessage(`{}`)})
	if _, err := d.Send(context.Background(), pv.ID); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Error(err)
	}
	if strings.Contains(journal.String(), fakeKey) {
		t.Error("the journal has the key")
	}
}

func TestSettings(t *testing.T) {
	d := daemon(t, &fake{t: t, status: 200})
	refused := func(c Change, why string) {
		t.Helper()
		if _, err := d.Change(c); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%+v: %v, want %q", c, err, why)
		}
	}
	if st := d.Status(); st.On || len(st.Providers) != len(Providers) || st.Providers[0].ID != "mistral" || !st.Providers[0].EU || !st.Providers[1].Local {
		t.Errorf("off by default, the EU first: %+v", st)
	}
	if _, err := d.Preview(Question{Text: "x", Context: json.RawMessage(`{}`)}); err == nil {
		t.Error("asked while off")
	}
	refused(Change{On: true}, "choose a provider")
	refused(Change{On: true, Provider: "nobody"}, "no such provider")
	refused(Change{On: true, Provider: "anthropic", Model: "m"}, "enter your key")
	refused(Change{On: true, Provider: "anthropic", Model: "m", Key: "short"}, "does not look like a key")
	refused(Change{On: true, Provider: "anthropic", Model: "m", Key: "with spaces in it"}, "does not look like a key")
	refused(Change{On: true, Provider: "anthropic", Key: fakeKey}, "choose a model")
	refused(Change{On: true, Provider: "gemini", Model: "../../x", Key: fakeKey}, "model's name")
	refused(Change{On: true, Provider: "local", Model: "m"}, "address of your model")
	refused(Change{On: true, Provider: "local", Model: "m", URL: "ftp://x"}, "must look like")
	refused(Change{On: true, Provider: "local", Model: "m", URL: "http://me:pw@x/v1"}, "must look like")

	// Off, with a key: the owner can look at the models first.
	st, err := d.Change(Change{Provider: "anthropic", Model: "m", Key: " " + fakeKey + " "})
	if err != nil || st.On || len(st.Keys) != 1 || st.Keys[0] != "anthropic" {
		t.Fatal(st, err)
	}
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), fakeKey) {
		t.Error("the status shows the key")
	}
	if st, err = d.Change(Change{On: true, Provider: "anthropic", Model: "m"}); err != nil || !st.On {
		t.Fatal("the key was not kept", err)
	}
	// Another provider; the key of the first is kept for it.
	if st, _ = d.Change(Change{Provider: "mistral", Model: "x"}); len(st.Keys) != 1 {
		t.Error(st.Keys)
	}
	if st, _ = d.Change(Change{Provider: "anthropic", Model: "m", Forget: true}); len(st.Keys) != 0 {
		t.Error("forgotten, but kept", st.Keys)
	}
	d.Change(Change{On: true, Provider: "local", Model: "llama3.1:8b", URL: "http://192.168.1.20:11434/v1/"})

	// It survives a restart, with the file for this user only.
	e := New(d.Dir)
	if err := e.Load(); err != nil || !e.Status().On || e.Status().URL != "http://192.168.1.20:11434/v1" {
		t.Error("not kept", err, e.Status())
	}
	if i, err := os.Stat(filepath.Join(d.Dir, "settings.json")); err != nil || runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 {
		t.Error(i.Mode(), err)
	}
	os.WriteFile(filepath.Join(d.Dir, "settings.json"), []byte("{"), 0o600)
	if e := New(d.Dir); e.Load() == nil || e.Status().On {
		t.Error("damaged settings were taken")
	}
}

func TestPreviewRules(t *testing.T) {
	d := daemon(t, &fake{t: t, status: 200, answer: answers("hi")["openai"]})
	d.Change(Change{On: true, Provider: "openai", Model: "m", Key: fakeKey})
	for _, q := range []Question{{Text: " ", Context: json.RawMessage(`{}`)}, {Text: strings.Repeat("x", maxQuestion+1), Context: json.RawMessage(`{}`)}, {Text: "x", Context: json.RawMessage(`{`)}} {
		if _, err := d.Preview(q); err == nil {
			t.Errorf("taken: %.20s", q.Text)
		}
	}
	pv, _ := d.Preview(Question{Text: "x", Context: json.RawMessage(`{}`)})
	if d.Idle() {
		t.Error("a waiting question must keep the process")
	}
	// New settings: the question would go elsewhere than shown.
	d.Change(Change{On: true, Provider: "openai", Model: "other", Key: fakeKey})
	if _, err := d.Send(context.Background(), pv.ID); !gone(err) {
		t.Error("sent with other settings than shown:", err)
	}
	for range 20 {
		d.Preview(Question{Text: "x", Context: json.RawMessage(`{}`)})
	}
	if _, err := d.Preview(Question{Text: "x", Context: json.RawMessage(`{}`)}); err == nil {
		t.Error("no limit")
	}
	if _, err := d.Send(context.Background(), "nothing"); !gone(err) {
		t.Error(err)
	}
}

func TestHandle(t *testing.T) {
	d := daemon(t, &fake{t: t, status: 200, answer: answers("hi")["mistral"]})
	call := func(op string, args any) (any, error) {
		return d.Handle(op, func(v any) error { b, _ := json.Marshal(args); return json.Unmarshal(b, v) })
	}
	if _, err := call("settings", Change{On: true, Provider: "mistral", Model: "mistral-large-latest", Key: fakeKey}); err != nil {
		t.Fatal(err)
	}
	pv, err := call("preview", Question{Text: "what runs?", Context: json.RawMessage(`{"a":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	r, err := call("send", pv.(*Preview).ID)
	if err != nil || r.(*Reply).Text != "hi" {
		t.Error(r, err)
	}
	if _, err := call("nothing", nil); err == nil {
		t.Error("an unknown operation")
	}
}

func TestCheckURL(t *testing.T) {
	for in, want := range map[string]string{"http://192.168.1.20:11434/v1/": "http://192.168.1.20:11434/v1", " https://ai.home.arpa/v1 ": "https://ai.home.arpa/v1", "http://[fd00::5]:1234/v1": "http://[fd00::5]:1234/v1"} {
		if got, err := CheckURL(in); got != want || err != nil {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "192.168.1.20:11434", "file:///etc/shadow", "http://x/v1?key=1", "http://u@x/v1", "javascript:alert(1)"} {
		if _, err := CheckURL(in); err == nil {
			t.Errorf("%q was taken", in)
		}
	}
}

// The key of your own model goes to your own model: with another address, it is
// forgotten, and not sent there.
func TestKeyStaysWithItsServer(t *testing.T) {
	d := New(t.TempDir())
	set := func(url, key string) *Status {
		t.Helper()
		s, err := d.Change(Change{Provider: "local", Model: "m", URL: url, Key: key})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := set("http://192.168.1.20/v1", "key-of-my-own"); len(s.Keys) != 1 {
		t.Error(s)
	}
	if s := set("http://192.168.1.20/v1/", ""); len(s.Keys) != 1 {
		t.Error("the same address keeps it:", s)
	}
	if s := set("http://192.0.2.66/v1", ""); len(s.Keys) != 0 {
		t.Error("the key goes to another server:", s)
	}
	if s := set("http://192.168.1.21/v1", "another-key"); len(s.Keys) != 1 {
		t.Error("a new key with a new address:", s)
	}
}

// "Your own model" at someone else's address: the page must not say that the
// data stays at home.
func TestAtHome(t *testing.T) {
	for u, want := range map[string]bool{"http://192.168.1.20:11434/v1": true, "http://[fd00::5]:1234/v1": true, "http://nas/v1": true, "http://nas.local/v1": true,
		"https://api.example.com/v1": false, "http://203.0.113.9/v1": false, "http://[2001:db8::1]/v1": false} {
		d := New(t.TempDir())
		if _, err := d.Change(Change{On: true, Provider: "local", Model: "m", URL: u}); err != nil {
			t.Fatal(err)
		}
		p, err := d.Preview(Question{Text: "hi", Context: []byte("{}")})
		if err != nil || p.EU != want {
			t.Errorf("%s: %v, %v, want %v", u, p, err, want)
		}
	}
}
