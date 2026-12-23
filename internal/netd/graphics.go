package netd

import (
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/graphics"
	"github.com/comfuzio/thermopylae-os/internal/load"
)

// The guard of the graphics chip: thermo-netd looks at the temperature while a
// container may use the chip, see internal/graphics/guard.go.

// HotFile exists while no container may use the graphics chip, and says why.
// It is a file, so that a restart of thermo-netd does not forget it.
const HotFile = ContainerRun + "/graphics-hot"

// chipSeen looks for the chip once: it is soldered in, or in a slot.
var chipSeen = sync.OnceValue(func() bool {
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return graphics.Chip("", strings.TrimSpace(string(release)), graphics.Supported(""))
})

func hasChip() bool { return chipSeen() || graphics.Node("", graphics.Supported("")) != "" }

func tooHot() string {
	b, _ := os.ReadFile(HotFile)
	return strings.TrimSpace(string(b))
}

// GraphicsStatus is the graphics chip as the guard sees it.
type GraphicsStatus struct {
	State   graphics.State `json:"state"`                 // normal, slow, stopped
	Temp    *float64       `json:"temperature,omitempty"` // °C, of the processor
	MHz     int            `json:"mhz,omitempty"`         // its top speed now
	Slow    float64        `json:"slow"`                  // °C, the limits
	Stop    float64        `json:"stop"`
	Problem string         `json:"problem,omitempty"`
}

type heat struct {
	mu  sync.Mutex
	now *GraphicsStatus
}

func (h *heat) status() *GraphicsStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *heat) set(s *GraphicsStatus) {
	h.mu.Lock()
	h.now = s
	h.mu.Unlock()
}

// graphicsContainers are the units that use the graphics chip.
func (d *Daemon) graphicsContainers() (names []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg != nil {
		for _, x := range d.cfg.Containers {
			if x.Graphics && !x.Stopped {
				names = append(names, x.Name)
			}
		}
	}
	return names
}

func (d *Daemon) guardGraphics() {
	var g graphics.Guard
	if tooHot() != "" {
		g.State = graphics.Stopped
	}
	said := ""
	for ; ; time.Sleep(graphics.Every) {
		names := d.graphicsContainers()
		drv := graphics.Supported("")
		chip := graphics.Node("", drv) != ""
		// Without such a container, or before the driver found a chip, there is
		// nothing to guard: `thermo container-run` then says why it does not
		// start. After a stop for heat it goes on, so that a changed
		// configuration is no way around it.
		if (len(names) == 0 || !chip) && g.State != graphics.Stopped {
			g = graphics.Guard{}
			d.heat.set(nil)
			continue
		}
		g.Limits = drv.Limits
		temp := load.Temperature("")
		if g.Look(time.Now(), temp) {
			d.heatChanged(&g, temp, names)
		}
		s := &GraphicsStatus{State: g.State, Temp: temp, Slow: g.Limits.Slow, Stop: g.Limits.Stop, Problem: tooHot()}
		if chip {
			mhz := g.Limits.MHz
			if g.State != graphics.Normal {
				mhz = 0
			}
			n, err := graphics.SetSpeed("", drv, mhz)
			if s.MHz = n; err != nil {
				s.Problem = strings.TrimSpace(s.Problem + "\n" + err.Error())
				if err.Error() != said {
					log.Print(err)
				}
				said = err.Error()
			}
		}
		if len(names) == 0 {
			s = nil
		}
		d.heat.set(s)
	}
}

// heatChanged stops the containers or starts them again, and tells about it.
func (d *Daemon) heatChanged(g *graphics.Guard, temp *float64, names []string) {
	list := strings.Join(names, ", ")
	at := ""
	if temp != nil {
		at = fmt.Sprintf("%.0f °C", *temp)
	}
	back := tooHot() != ""
	switch g.State {
	case graphics.Stopped:
		why := fmt.Sprintf("stopped because the processor was at %s. It starts again after %s below %.0f °C", at, minutes(g.Limits.Back), g.Limits.Cool)
		if g.Blind {
			why = "stopped because the router cannot read the temperature of its processor any more"
		}
		// The file first: nothing starts them again in between.
		if _, err := writeFile(HotFile, []byte(why+"\n")); err != nil {
			log.Print(err)
		}
		for _, n := range names {
			if err := service("stop", unitOf(n)); err != nil {
				log.Print(err)
			}
		}
		if g.Blind {
			d.news.alert("error", alerts.Heat, list, "The router cannot read the temperature of its processor any more, so it stopped what uses the graphics chip: %s.", list)
		} else {
			d.news.alert("error", alerts.Heat, list, "The processor is at %s. To keep the router working, the router stopped what uses the graphics chip: %s. It starts again when it is cool.", at, list)
		}
	case graphics.Slow:
		if !back {
			d.news.alert("warning", alerts.Heat, list, "The processor is at %s. The graphics chip now runs at its lowest speed, so %s may be slow.", at, list)
			return
		}
		os.Remove(HotFile)
		for _, n := range names {
			if err := service("start", unitOf(n)); err != nil {
				log.Print(err)
			}
		}
		if len(names) > 0 {
			d.news.alert("info", alerts.Heat, list, "The processor is cool again, at %s. The router started again: %s.", at, list)
		}
	case graphics.Normal:
		d.news.alert("info", alerts.Heat, list, "The processor is cool again, at %s. The graphics chip runs at its usual speed.", at)
	}
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}
