package main

// Countries from the command line. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/countries"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func countriesCommand(args []string) error {
	switch {
	case len(args) == 0:
		var s netd.CountriesStatus
		if err := rpc.Call(rpc.Netd, "countries", nil, &s, 15*time.Second); err != nil {
			return rootHint(err)
		}
		printCountries(&s)
		return nil
	case args[0] == "find" && len(args) == 2:
		var a netd.CountryAnswer
		if err := rpc.Call(rpc.Netd, "country", args[1], &a, 15*time.Second); err != nil {
			return rootHint(err)
		}
		switch {
		case a.Country == "":
			fmt.Printf("%s is in no country that the router knows of.\n", a.Address)
		default:
			fmt.Printf("%s is in %s.\n", a.Address, a.Country)
		}
		if a.Never {
			fmt.Println("The rules about countries never refuse it.")
		}
		for _, r := range a.Refused {
			fmt.Printf("  refused by: %s %s\n", r.Kind, r.Name)
		}
		return nil
	case args[0] == "update" && len(args) <= 2:
		return updateCountries(args[1:])
	}
	return errors.New("usage: thermo countries [find ADDRESS | update [FILE]]")
}

func printCountries(s *netd.CountriesStatus) {
	switch {
	case !s.Data.Ready:
		fmt.Println("There is no data about countries yet.")
	case s.Data.Month == "":
		fmt.Printf("Data of %d countries, from a file.\n", s.Data.Countries)
	default:
		fmt.Printf("Data of %d countries, from %s. IP Geolocation by DB-IP, https://db-ip.com\n", s.Data.Countries, s.Data.Month)
	}
	if s.Data.Error != "" {
		fmt.Printf("The last update failed: %s\n", s.Data.Error)
	}
	for _, r := range s.Rules {
		what := "not"
		if r.Only {
			what = "only"
		}
		fmt.Printf("  %-9s %-22s %s %s: %d refused\n", r.Kind, r.Name, what, strings.Join(r.Codes, " "), r.Refused)
	}
	if len(s.Refused) > 0 {
		fmt.Println("\nRefused in the last hour")
	}
	for _, r := range s.Refused {
		from := "from the internet"
		if r.Device.IsValid() {
			from = "wanted by " + r.Device.String()
		}
		country := r.Country
		if country == "" {
			country = "--"
		}
		fmt.Printf("  %s  %s  %-39s %s %d, %s\n", r.Time.Local().Format("15:04:05"), country, r.Address, r.Protocol, r.Port, from)
	}
}

// updateCountries waits for the update. With a file, that is taken instead of
// the download: DB-IP's table, as it is or unpacked.
func updateCountries(args []string) error {
	if len(args) == 1 {
		b, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		// A download that waits for the internet would keep the file waiting, too.
		if out, err := exec.Command("systemctl", "stop", "thermo-countries.service").CombinedOutput(); err != nil {
			return errors.New(strings.TrimSpace(string(out)))
		}
		if err := os.WriteFile(countries.Import, b, 0o644); err != nil {
			return rootHint(err)
		}
		defer os.Remove(countries.Import)
	}
	if err := rpc.Call(rpc.Netd, "countries-update", nil, nil, 30*time.Second); err != nil {
		return rootHint(err)
	}
	// This one waits. It joins the start that the router asked for.
	if out, err := exec.Command("systemctl", "start", "thermo-countries.service").CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	r := countries.Last(countries.Dir)
	if r.Error != "" {
		return errors.New(r.Error)
	}
	if r.Month == "" {
		fmt.Println("The router uses the data of your file.")
	} else {
		fmt.Printf("The router has the data of %s.\n", r.Month)
	}
	return nil
}

func countriesUpdate(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo countries-update DIR")
	}
	return countries.Update(args[0], time.Now())
}
