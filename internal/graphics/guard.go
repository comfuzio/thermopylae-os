package graphics

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The graphics chip shares its heat and its power with the processor that
// routes. At 105 °C the hardware slows everything down, routing too. The guard
// acts before that: first the chip gets its lowest speed, then its containers
// are stopped. Without a temperature there is no guard, and so no container.

// Limits are the numbers of the guard, from the image.
type Limits struct {
	MHz  int           // the most the chip may do, ever
	Slow float64       // °C: from here on its lowest speed
	Stop float64       // °C: from here on its containers are stopped
	Cool float64       // °C: below this it has cooled down
	Back time.Duration // how long it must be cool before the containers start again
}

// Usual are the limits if the image names no others. Never above Stop.
var Usual = Limits{MHz: 450, Slow: 85, Stop: 95, Cool: 75, Back: 5 * time.Minute}

const (
	// Every is the time between two looks at the temperature.
	Every = 2 * time.Second
	// inRow so many looks must agree: a processor is hot for a moment often.
	inRow = 3
	// calm is how long it must be cool for full speed again.
	calm = time.Minute
)

// State of the guard.
type State string

const (
	Normal  State = "normal"
	Slow    State = "slow"    // the lowest speed
	Stopped State = "stopped" // no container may use the chip
)

// Guard decides from one temperature after the other.
type Guard struct {
	Limits Limits
	State  State
	Blind  bool // it stopped because no temperature could be read

	warm, hot, blind int
	cool             time.Time // since when
}

// Look takes the next temperature, nil if there is none, and tells whether the
// state is another one now.
func (g *Guard) Look(now time.Time, temp *float64) bool {
	was := g.State
	if g.State == "" {
		g.State, was = Normal, Normal
	}
	if temp == nil {
		g.warm, g.hot, g.cool = 0, 0, time.Time{}
		if g.blind++; g.blind >= inRow && g.State != Stopped {
			g.State, g.Blind = Stopped, true
		}
		return g.State != was
	}
	g.blind = 0
	count := func(n *int, on bool) {
		if *n++; !on {
			*n = 0
		}
	}
	count(&g.warm, *temp >= g.Limits.Slow)
	count(&g.hot, *temp >= g.Limits.Stop)
	if *temp >= g.Limits.Cool {
		g.cool = time.Time{}
	} else if g.cool.IsZero() {
		g.cool = now
	}
	rested := func(d time.Duration) bool { return !g.cool.IsZero() && now.Sub(g.cool) >= d }
	switch {
	case g.State != Stopped && g.hot >= inRow:
		g.State, g.Blind = Stopped, false
	case g.State == Normal && g.warm >= inRow:
		g.State = Slow
	case g.State == Stopped && rested(g.Limits.Back):
		// Gently: full speed only if it stays cool with the containers at work.
		g.State, g.Blind, g.cool = Slow, false, time.Time{}
	case g.State == Slow && rested(min(calm, g.Limits.Back)):
		g.State = Normal
	}
	return g.State != was
}

// ErrSpeed is why a container does not start if the chip obeys no limit.
var ErrSpeed = errors.New("the speed of the graphics chip cannot be limited on this machine")

// SetSpeed limits the chip to mhz, or to its lowest speed for 0, and returns
// what it is limited to now. It writes only what is not right yet.
func SetSpeed(root string, d Driver, mhz int) (int, error) {
	parts, _ := filepath.Glob(root + "/sys/class/drm/card*/gt/gt*")
	limit := 0
	for _, gt := range parts {
		if l, err := os.Readlink(filepath.Join(gt, "../../device/driver")); err != nil || filepath.Base(l) != d.Name {
			continue
		}
		read := func(name string) int {
			b, _ := os.ReadFile(filepath.Join(gt, "rps_"+name+"_freq_mhz"))
			n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return n
		}
		lowest, highest := read("RPn"), read("RP0")
		if lowest <= 0 || highest < lowest {
			return 0, ErrSpeed
		}
		want := min(max(mhz, lowest), highest)
		// The driver takes no top speed below the bottom one, and "boost" goes
		// above the top speed.
		for _, x := range []struct {
			name string
			mhz  int
		}{{"min", lowest}, {"boost", want}, {"max", want}} {
			if read(x.name) == x.mhz {
				continue
			}
			if err := os.WriteFile(filepath.Join(gt, "rps_"+x.name+"_freq_mhz"), []byte(strconv.Itoa(x.mhz)), 0o644); err != nil {
				return 0, fmt.Errorf("%w: %v", ErrSpeed, err)
			}
		}
		limit = max(limit, want)
	}
	if limit == 0 {
		return 0, ErrSpeed
	}
	return limit, nil
}
