package netd

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSleepers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		on := map[string]bool{"100.92.0.7": true}
		var pings atomic.Int32
		s := sleepers{ping: func(a string) bool { pings.Add(1); time.Sleep(2 * time.Second); return on[a] }}
		look := func() (out [4]string) {
			l := []VPNDevice{{Addresses: []string{"100.92.0.7"}, State: "idle"}, {Addresses: []string{"100.92.0.8"}, State: "idle"}, {State: "idle"}, {Addresses: []string{"100.92.0.9"}, State: "online"}}
			s.settle(l, time.Now())
			for i, x := range l {
				out[i] = x.State
			}
			synctest.Wait()
			return out
		}
		expect := func(when string, want [4]string, n int32) {
			t.Helper()
			if got := look(); got != want || pings.Load() != n {
				t.Errorf("%s: %v, %d pings", when, got, pings.Load())
			}
		}
		expect("at first", [4]string{"idle", "idle", "offline", "online"}, 2)
		expect("while it asks", [4]string{"idle", "idle", "offline", "online"}, 2)
		time.Sleep(3 * time.Second)
		expect("answered", [4]string{"online", "offline", "offline", "online"}, 2)
		delete(on, "100.92.0.7")
		time.Sleep(askSleeper)
		expect("the old answer, and it asks again", [4]string{"online", "offline", "offline", "online"}, 4)
		time.Sleep(3 * time.Second)
		expect("gone", [4]string{"offline", "offline", "offline", "online"}, 4)
	})
}
