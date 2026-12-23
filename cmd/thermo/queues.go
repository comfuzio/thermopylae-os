package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// queues shows the last tests of the delay, or runs one.
func queues(args []string) error {
	if os.Geteuid() != 0 {
		return rootHint(os.ErrPermission)
	}
	if len(args) == 0 {
		var q netd.QueueTests
		if err := rpc.Call(rpc.Netd, "queue-tests", nil, &q, 30*time.Second); err != nil {
			return err
		}
		if q.Running != "" {
			fmt.Printf("A test of %s is running.\n", q.Running)
		}
		for _, t := range q.Last {
			printQueueTest(t)
		}
		if len(q.Last) == 0 {
			fmt.Println("No tests yet. Run: thermo queues test WAN")
		}
		return nil
	}
	fs := flag.NewFlagSet("queues test", flag.ContinueOnError)
	server := fs.String("server", "", "the speed test server, default "+netd.SpeedServer)
	asJSON := fs.Bool("json", false, "print JSON")
	if args[0] != "test" || fs.Parse(args[1:]) != nil || fs.NArg() != 1 {
		return errors.New("usage: thermo queues [test [-server URL] [-json] WAN]")
	}
	if !*asJSON {
		fmt.Println("Measuring the delay without load, while downloading and while uploading: about 25 seconds.")
	}
	var t netd.QueueTest
	if err := rpc.Call(rpc.Netd, "queue-test", netd.QueueTestArgs{WAN: fs.Arg(0), Server: *server}, &t, 2*time.Minute); err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(t)
	}
	printQueueTest(t)
	return nil
}

func printQueueTest(t netd.QueueTest) {
	on := map[bool]string{true: "on", false: "off"}[t.Shaped]
	fmt.Printf("%s, smart queues %s, %s:\n  delay %.0f ms without load, %+.0f ms while downloading (%.1f Mbit/s), %+.0f ms while uploading (%.1f Mbit/s)\n",
		t.WAN, on, t.Time.Local().Format("2006-01-02 15:04"), t.Idle, t.Down-t.Idle, float64(t.DownKbit)/1000, t.Up-t.Idle, float64(t.UpKbit)/1000)
}
