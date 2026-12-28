package screen

import (
	"regexp"
	"time"
)

// Action is what a key asks for.
type Action int

const (
	None Action = iota
	Login
	Emergency
)

// Input is what was typed so far. F9 asks before it does anything, and is
// answered by another key, so that a key that is held down does nothing.
type Input struct {
	Name  string
	Rows  int // the size a serial terminal told, 0 if none did
	Cols  int
	asked time.Time // when F9 was pressed, or zero
	note  string
	until time.Time // how long the note stays
	rest  string    // the start of a key that has not arrived whole
	since time.Time // when that start arrived
}

const patience = 15 * time.Second

var (
	userName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,30}$`)
	sizes    = regexp.MustCompile(`^\[(\d{1,3});(\d{1,3})R$`)
)

func (i *Input) say(now time.Time, s string) { i.note, i.until = s, now.Add(patience) }

// tick forgets what is too old.
func (i *Input) tick(now time.Time) {
	if now.After(i.until) {
		i.note = ""
	}
	if !i.asked.IsZero() && now.Sub(i.asked) > patience {
		i.asked = time.Time{}
	}
	if i.rest == "\x1b" && now.Sub(i.since) > time.Second/2 { // the key Esc alone
		i.rest, i.asked, i.note = "", time.Time{}, ""
	}
}

// key takes one key from the start of s. ok is false if more must arrive.
func key(s string) (k string, n int, ok bool) {
	if s[0] != 0x1b {
		return s[:1], 1, true
	}
	if len(s) == 1 {
		return "", 0, false
	}
	switch s[1] {
	case 'O':
		if len(s) < 3 {
			return "", 0, false
		}
		return s[1:3], 3, true
	case '[':
		from := 2
		if len(s) > 2 && s[2] == '[' { // F1 to F5 of the Linux console
			from = 3
		}
		for j := from; j < len(s); j++ {
			if s[j] >= 0x40 && s[j] <= 0x7e {
				return s[1 : j+1], j + 1, true
			}
			if j > 16 {
				return "", j, true
			}
		}
		return "", 0, false
	}
	return "\x1b", 1, true
}

// Type takes what came from the keyboard.
func (i *Input) Type(s string, now time.Time, emergency bool) Action {
	i.tick(now)
	s = i.rest + s
	i.rest = ""
	for len(s) > 0 {
		k, n, ok := key(s)
		if !ok {
			i.rest, i.since = s, now
			return None
		}
		s = s[n:]
		if m := sizes.FindStringSubmatch(k); m != nil {
			i.Rows, i.Cols = int(number(m[1])), int(number(m[2]))
			continue
		}
		if k == "[20~" { // F9
			if emergency {
				i.say(now, "The emergency goes on already. Log in to end it: thermo emergency off")
			} else if i.asked.IsZero() {
				i.asked, i.note = now, ""
			}
			continue
		}
		if !i.asked.IsZero() {
			i.asked = time.Time{}
			if k == "y" || k == "Y" {
				return Emergency
			}
			i.say(now, "Nothing was cut.")
			continue
		}
		switch c := k[max(0, len(k)-1):]; {
		case k == "\r" || k == "\n":
			if i.Name == "" {
				continue
			}
			if !userName.MatchString(i.Name) {
				i.Name = ""
				i.say(now, "This is not a user name.")
				continue
			}
			return Login
		case k == "\x7f" || k == "\b":
			i.Name = i.Name[:max(0, len(i.Name)-1)]
		case k == "\x15" || k == "\x03": // Ctrl+U, Ctrl+C
			i.Name = ""
		case len(k) == 1 && c > " " && c < "\x7f" && len(i.Name) < 31:
			i.Name += c
			i.note = ""
		}
	}
	return None
}

// hint is the line above the login.
func (i *Input) hint(emergency bool) line {
	switch {
	case !i.asked.IsZero():
		return line{{alarm, " Cut EVERY connection of this router, also yours? Y = yes, any other key = no "}}
	case i.note != "":
		return line{{yellow, i.note}}
	case emergency:
		return line{{alarm, " EMERGENCY: connections are cut. Log in to end it: thermo emergency off "}}
	}
	return line{{red, "F9"}, {"", "  Under attack? Cuts every connection, after asking"}}
}
