package compile

import (
	"fmt"
	"strings"
	"time"
)

// SpeedUpdate opens the port of the speed test server for these interfaces and
// so long, and closes it for all others. SPDX-License-Identifier: AGPL-3.0-or-later
func SpeedUpdate(devs []string, left time.Duration) string {
	s := "flush set inet thermopylae speed_ifs\n"
	n := int(left / time.Second)
	if n <= 0 || len(devs) == 0 {
		return s
	}
	var all []string
	for _, d := range devs {
		all = append(all, fmt.Sprintf("%q timeout %ds", d, n))
	}
	return s + fmt.Sprintf("add element inet thermopylae speed_ifs { %s }\n", strings.Join(all, ", "))
}
