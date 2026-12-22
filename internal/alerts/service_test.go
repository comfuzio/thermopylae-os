package alerts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// fake records what it was sent, and fails while fail is set.
type fake struct {
	got  []string
	fail error
}

func (f *fake) Send(_ context.Context, text string) error {
	if f.fail != nil {
		return f.fail
	}
	f.got = append(f.got, text)
	return nil
}

func wants(kinds ...Kind) func(Kind) bool {
	return func(k Kind) bool { return k == Test || slices.Contains(kinds, k) }
}

func noJitter() float64 { return 0 }

func open(t *testing.T, dir string) *Service {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestServiceDelivers(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	team, quiet := &fake{}, &fake{}
	s.SetChannels("gate", []Channel{
		{Name: "team", Wants: wants(WANDown), Sender: team, Key: "a"},
		{Name: "quiet", Wants: wants(VPNDown), Sender: quiet, Key: "b"},
	})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "internet connection wan1 is down", Details: "192.0.2.7"}, at(0))
	s.Step(context.Background(), at(0), noJitter)
	if len(team.got) != 1 || team.got[0] != "gate: internet connection wan1 is down" {
		t.Fatalf("team got %q", team.got)
	}
	if len(quiet.got) != 0 {
		t.Fatalf("a channel got a kind it did not choose: %q", quiet.got)
	}
	if l := s.List(); len(l) != 1 || l[0].ID == 0 {
		t.Fatalf("list: %+v", l)
	}
	// The list survives a restart.
	if l := open(t, dir).List(); len(l) != 1 || l[0].Text != "internet connection wan1 is down" {
		t.Fatalf("list after reopening: %+v", l)
	}
}

func TestServiceDetailsOnlyWhereAllowed(t *testing.T) {
	s := open(t, t.TempDir())
	plain, full := &fake{}, &fake{}
	s.SetChannels("gate", []Channel{
		{Name: "plain", Wants: wants(WANDown), Sender: plain, Key: "a"},
		{Name: "full", Wants: wants(WANDown), Sender: full, Details: true, Key: "b"},
	})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "wan1 is down", Details: "address 192.0.2.7"}, at(0))
	s.Step(context.Background(), at(0), noJitter)
	if strings.Contains(plain.got[0], "192.0.2.7") || !strings.Contains(full.got[0], "192.0.2.7") {
		t.Fatalf("plain %q, full %q", plain.got, full.got)
	}
}

func TestServiceRetriesWhileOffline(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	team := &fake{fail: &Temporary{Err: errors.New("no route to host")}}
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown), Sender: team, Key: "a"}})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "wan1 is down"}, at(0))
	s.Step(context.Background(), at(0), noJitter)
	st := s.Statuses()[0]
	if st.State != "retrying" || st.Waiting != 1 || !strings.Contains(st.Error, "no route") {
		t.Fatalf("status while offline: %+v", st)
	}
	// Not before the wait is over: 30 s after the first try.
	team.fail = nil
	s.Step(context.Background(), at(0).Add(20*time.Second), noJitter)
	if len(team.got) != 0 {
		t.Fatal("retried too early")
	}
	// The queue survives a restart, too.
	s = open(t, dir)
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown), Sender: team, Key: "a"}})
	s.Step(context.Background(), at(1), noJitter)
	if len(team.got) != 1 {
		t.Fatalf("not delivered when back online: %q", team.got)
	}
	if st := s.Statuses()[0]; st.State != "ok" || st.Waiting != 0 || st.Error != "" {
		t.Fatalf("status after delivery: %+v", st)
	}
}

func TestServiceWaitsAsAsked(t *testing.T) {
	s := open(t, t.TempDir())
	team := &fake{fail: &Temporary{Err: errors.New("slow down"), After: 10 * time.Minute}}
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown), Sender: team, Key: "a"}})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "x"}, at(0))
	s.Step(context.Background(), at(0), noJitter)
	team.fail = nil
	s.Step(context.Background(), at(5), noJitter)
	if len(team.got) != 0 {
		t.Fatal("sent before the wait the service asked for")
	}
	s.Step(context.Background(), at(10), noJitter)
	if len(team.got) != 1 {
		t.Fatal("not sent after the wait")
	}
}

func TestServiceGivesUpAfterADay(t *testing.T) {
	s := open(t, t.TempDir())
	team := &fake{fail: &Temporary{Err: errors.New("offline")}}
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown), Sender: team, Key: "a"}})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "x"}, at(0))
	for m := 0; m <= 25*60; m += 30 {
		s.Step(context.Background(), at(m), noJitter)
	}
	st := s.Statuses()[0]
	if st.Waiting != 0 || !strings.HasPrefix(st.Error, "gave up after a day") {
		t.Fatalf("status: %+v", st)
	}
}

func TestServiceStopsWhenRefused(t *testing.T) {
	s := open(t, t.TempDir())
	team := &fake{fail: &Refused{Status: 404, Text: "Unknown Webhook"}}
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown, WANUp), Sender: team, Key: "a"}})
	s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "down"}, at(0))
	s.Step(context.Background(), at(0), noJitter)
	if st := s.Statuses()[0]; st.State != "refused" || st.Waiting != 0 || !strings.Contains(st.Error, "Unknown Webhook") {
		t.Fatalf("status: %+v", st)
	}
	// Nothing more is queued for it.
	s.Add(Alert{Kind: WANDown, Subject: "wan2", Text: "down"}, at(1))
	if st := s.Statuses()[0]; st.Waiting != 0 {
		t.Fatalf("a refused channel got new messages: %+v", st)
	}
	// A test that gets through puts it back in use.
	team.fail = nil
	if err := s.Test(context.Background(), "team", at(2)); err != nil {
		t.Fatal(err)
	}
	if st := s.Statuses()[0]; st.State != "ok" {
		t.Fatalf("after a good test: %+v", st)
	}
	if !strings.Contains(team.got[0], "a test message") {
		t.Errorf("test text: %q", team.got)
	}
	// So does a new webhook.
	team.fail = &Refused{Status: 401, Text: "Invalid Webhook Token"}
	s.Add(Alert{Kind: WANDown, Subject: "wan3", Text: "down"}, at(3))
	s.Step(context.Background(), at(3), noJitter)
	s.SetChannels("gate", []Channel{{Name: "team", Wants: wants(WANDown, WANUp), Sender: team, Key: "b"}})
	if st := s.Statuses()[0]; st.State != "ok" {
		t.Fatalf("after a new webhook: %+v", st)
	}
}

func TestServiceTestUnknownChannel(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.Test(context.Background(), "nope", at(0)); err == nil {
		t.Fatal("a test to a channel that does not exist must fail")
	}
}

func TestServiceListIsBounded(t *testing.T) {
	s := open(t, t.TempDir())
	for i := range ListSize + 20 {
		s.Add(Alert{Kind: WANDown, Subject: "wan1", Text: "x"}, at(0).Add(time.Duration(i)*time.Millisecond))
	}
	l := s.List()
	if len(l) != ListSize || l[0].ID <= l[1].ID {
		t.Fatalf("want %d, newest first; got %d", ListSize, len(l))
	}
}
