package dyndns

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

func asTemporary(err error, t **Temporary) bool { return errors.As(err, t) }

const (
	// refresh tells the service the same address again, because some forget
	// names that nobody updates for a month.
	refresh = 28 * 24 * time.Hour
	// between two updates of one name, whatever happens.
	between = time.Minute
	// lookAgain is how long an address that somebody outside told us is good.
	lookAgain = 5 * time.Minute
	// tell after a name could not be updated for this long.
	tell = time.Hour
)

// Line is an internet connection, in the order in which the router uses them.
type Line struct {
	Name   string
	Up     bool
	V4, V6 netip.Addr
}

// States of a name.
const (
	OK       = "ok"
	Waiting  = "waiting"  // not tried yet
	Retrying = "retrying" // the last try failed, another follows
	Stopped  = "refused"  // the service refused: nothing more until something changes
	Offline  = "offline"  // no connection, or no address on it
	Shared   = "shared"   // the provider shares the address among customers
)

// State is what the web interface shows about a name.
type State struct {
	Host    string    `json:"host"`
	State   string    `json:"state"`
	Error   string    `json:"error,omitempty"`
	WAN     string    `json:"wan,omitempty"`
	IPv4    string    `json:"ipv4,omitempty"` // what the service was told last
	IPv6    string    `json:"ipv6,omitempty"`
	Updated time.Time `json:"updated,omitzero"`
	Next    time.Time `json:"next,omitzero"` // the next try
	// Outside: the router is behind another one, and asked outside for its address.
	Outside bool `json:"outside,omitempty"`
}

// kept is what a restart must not forget, or a service would be told the same
// address again and again.
type kept struct {
	Key     string    `json:"key"` // of the settings that this belongs to
	IPv4    string    `json:"ipv4,omitempty"`
	IPv6    string    `json:"ipv6,omitempty"`
	Updated time.Time `json:"updated,omitzero"`
	Refused string    `json:"refused,omitempty"`
	Error   string    `json:"error,omitempty"`
	Tried   time.Time `json:"tried,omitzero"`
	Next    time.Time `json:"next,omitzero"`
	Fails   int       `json:"fails,omitempty"`
	Since   time.Time `json:"since,omitzero"` // of the failures
	Told    bool      `json:"told,omitempty"`
}

// Updater keeps the names up to date. Round is called by one goroutine; the
// other methods by any.
type Updater struct {
	Dir string
	// Send and Outside are the ways out: to a service, and to somebody who says
	// which address a connection has on the internet.
	Send    func(context.Context, Update) error
	Outside func(ctx context.Context, wan string) (netip.Addr, error)

	mu     sync.Mutex
	kept   map[string]*kept
	states []State
	seen   map[string]outside
}

type outside struct {
	inner, addr netip.Addr
	at          time.Time
}

const file = "dyndns.json"

func Open(dir string) *Updater {
	u := &Updater{Dir: dir, kept: map[string]*kept{}, seen: map[string]outside{}}
	if b, err := os.ReadFile(filepath.Join(dir, file)); err == nil && json.Unmarshal(b, &u.kept) != nil || u.kept == nil {
		u.kept = map[string]*kept{}
	}
	for k, v := range u.kept {
		if v == nil {
			delete(u.kept, k)
		}
	}
	return u
}

func (u *Updater) save() {
	b, _ := json.Marshal(u.kept)
	tmp := filepath.Join(u.Dir, file+".new")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, filepath.Join(u.Dir, file))
	}
}

// States are the names in the order of the configuration.
func (u *Updater) States() []State {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]State{}, u.states...)
}

// Again asks for a new try of a name in the next round, as after a repair at
// the service. It says whether there is such a name.
func (u *Updater) Again(host string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	k := u.kept[host]
	if k == nil {
		return false
	}
	// Between stays: a button must not get the name blocked either.
	*k = kept{Key: k.Key, IPv4: k.IPv4, IPv6: k.IPv6, Tried: k.Tried, Told: k.Told}
	return true
}

func key(n Name) string {
	n.WAN = "" // another connection is no other login
	b, _ := json.Marshal(n)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

var carrier = netip.MustParsePrefix("100.64.0.0/10")

// public says whether an address can be reached from the internet.
func public(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.IsPrivate() && !carrier.Contains(a)
}

// Round brings every name up to date that needs it. It returns the names that
// just turned out to be stuck, which is worth an alert.
func (u *Updater) Round(ctx context.Context, now time.Time, names []Name, lines []Line) (stuck []string) {
	states := make([]State, 0, len(names))
	hosts := map[string]bool{}
	for _, n := range names {
		hosts[n.Host] = true
		s, bad := u.one(ctx, now, n, lines)
		states = append(states, s)
		if bad {
			stuck = append(stuck, n.Host)
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.states = states
	forgot := false
	for h := range u.kept {
		if !hosts[h] {
			delete(u.kept, h)
			forgot = true
		}
	}
	if forgot {
		u.save()
	}
	return stuck
}

// line is the connection a name follows: its own, or the first that works.
func line(n Name, lines []Line) *Line {
	i := slices.IndexFunc(lines, func(l Line) bool { return l.Up && (n.WAN == "" || l.Name == n.WAN) })
	if i < 0 {
		return nil
	}
	return &lines[i]
}

func (u *Updater) one(ctx context.Context, now time.Time, n Name, lines []Line) (s State, stuck bool) {
	u.mu.Lock()
	k := u.kept[n.Host]
	if h := key(n); k == nil || k.Key != h {
		k = &kept{Key: h}
		u.kept[n.Host] = k
	}
	x := *k
	u.mu.Unlock()

	s = State{Host: n.Host, IPv4: x.IPv4, IPv6: x.IPv6, Updated: x.Updated}
	l := line(n, lines)
	if l == nil {
		s.State = Offline
		return s, false
	}
	s.WAN = l.Name
	up, shared, problem := Update{Name: n}, false, ""
	switch {
	case !l.V4.IsValid():
	case public(l.V4):
		up.V4 = l.V4
	case carrier.Contains(l.V4):
		shared = true
	default:
		s.Outside = true
		up.V4, problem = u.outside(ctx, now, l)
	}
	if n.IPv6 && public(l.V6) {
		up.V6 = l.V6
	}
	if !up.V4.IsValid() && !up.V6.IsValid() {
		switch {
		case problem != "":
			s.State, s.Error = Retrying, problem
		case shared:
			s.State = Shared
		default:
			s.State = Offline
		}
		return s, false
	}
	same := (!up.V4.IsValid() || up.V4.String() == x.IPv4) && (!up.V6.IsValid() || up.V6.String() == x.IPv6)
	switch {
	case x.Refused != "":
		s.State, s.Error = Stopped, x.Refused
		return s, false
	case same && !x.Updated.IsZero() && now.Sub(x.Updated) < refresh:
		s.State = OK
		return s, false
	case now.Before(x.Next):
		s.State, s.Error, s.Next = Retrying, x.Error, x.Next
		return s, false
	case !x.Tried.IsZero() && now.Sub(x.Tried) < between && !now.Before(x.Tried):
		s.State, s.Next = Waiting, x.Tried.Add(between)
		return s, false
	}

	err := u.Send(ctx, up)
	x.Tried = now
	var refused *Refused
	switch {
	case err == nil:
		if up.V4.IsValid() {
			x.IPv4 = up.V4.String()
		}
		if up.V6.IsValid() {
			x.IPv6 = up.V6.String()
		}
		x = kept{Key: x.Key, IPv4: x.IPv4, IPv6: x.IPv6, Updated: now, Tried: now}
		s.State, s.IPv4, s.IPv6, s.Updated = OK, x.IPv4, x.IPv6, now
	case errors.As(err, &refused):
		x.Refused = refused.Text
		s.State, s.Error = Stopped, x.Refused
		stuck = !x.Told
		x.Told = true
	default:
		x.Fails++
		if x.Since.IsZero() {
			x.Since = now
		}
		// 1, 2, 4 ... minutes, at most an hour, or what the service asks for.
		wait := min(time.Minute<<min(x.Fails-1, 6), time.Hour)
		if t := (*Temporary)(nil); errors.As(err, &t) {
			wait = max(wait, t.After)
		}
		x.Error, x.Next = err.Error(), now.Add(wait)
		s.State, s.Error, s.Next = Retrying, x.Error, x.Next
		if now.Sub(x.Since) >= tell && !x.Told {
			x.Told, stuck = true, true
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	*k = x
	u.save()
	return s, stuck
}

// outside asks what a connection behind another router is on the internet.
func (u *Updater) outside(ctx context.Context, now time.Time, l *Line) (netip.Addr, string) {
	o := u.seen[l.Name]
	if o.inner != l.V4 || now.Sub(o.at) >= lookAgain || now.Before(o.at) {
		a, err := u.Outside(ctx, l.Name)
		if err != nil && o.inner == l.V4 && o.addr.IsValid() {
			a = o.addr // the last answer is better than none
		}
		o = outside{l.V4, a, now}
		u.seen[l.Name] = o
	}
	if !public(o.addr) {
		return netip.Addr{}, "the router is behind another router, and could not find out its address on the internet"
	}
	return o.addr, ""
}

// Order sorts lines the way the router uses them: the lowest tier first.
func Order(lines []Line, tier func(name string) int) {
	slices.SortStableFunc(lines, func(a, b Line) int { return cmp.Compare(tier(a.Name), tier(b.Name)) })
}
