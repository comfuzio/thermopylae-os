package ping

import (
	"encoding/csv"
	"io"
	"strconv"
	"time"
)

// CSV writes a history as one row per series and step, for a spreadsheet.
func (h *History) CSV(w io.Writer) error {
	c := csv.NewWriter(w)
	c.Write([]string{"time", "path", "kind", "target", "sent", "lost", "loss_percent", "latency_ms", "jitter_ms", "max_ms"})
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, s := range h.Series {
		for _, p := range s.Points {
			rtt, jit, top := "", "", ""
			if p.Lost < p.Sent {
				rtt, jit, top = num(p.RTT), num(p.Jitter), num(p.Max)
			}
			loss := 0.0
			if p.Sent > 0 {
				loss = float64(p.Lost) * 100 / float64(p.Sent)
			}
			c.Write([]string{time.Unix(p.Time, 0).UTC().Format(time.RFC3339), s.Path, s.Kind, s.Target,
				strconv.Itoa(p.Sent), strconv.Itoa(p.Lost), num(round(loss)), rtt, jit, top})
		}
	}
	c.Flush()
	return c.Error()
}
