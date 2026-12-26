// Package gamecache knows the services whose downloads a LanCache keeps, and
// reads what it did from its log. The names come from uklans/cache-domains (MIT).
// SPDX-License-Identifier: AGPL-3.0-or-later
package gamecache

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/blocklists"
)

// Service is one whose downloads the cache keeps.
type Service struct {
	Name  string `json:"name"` // as LanCache calls it
	Title string `json:"title"`
	file  string
}

// Services that cache-domains has, without its test entry.
var Services = []Service{
	{"steam", "Steam", "steam"}, {"epicgames", "Epic Games", "epicgames"}, {"blizzard", "Battle.net", "blizzard"},
	{"riot", "Riot Games", "riot"}, {"origin", "EA", "origin"}, {"uplay", "Ubisoft", "uplay"},
	{"rockstar", "Rockstar Games", "rockstar"}, {"cod", "Call of Duty", "cod"}, {"xboxlive", "Xbox", "xboxlive"},
	{"sony", "PlayStation", "sony"}, {"nintendo", "Nintendo", "nintendo"}, {"wsus", "Windows Update", "windowsupdates"},
	{"wargaming", "Wargaming", "wargaming.net"}, {"warframe", "Warframe", "warframe"}, {"pathofexile", "Path of Exile", "pathofexile"},
	{"square", "Final Fantasy XIV", "square"}, {"arenanet", "Guild Wars", "arenanet"}, {"teso", "The Elder Scrolls Online", "teso"},
	{"bsg", "Escape from Tarkov", "bsg"}, {"frontier", "Frontier", "frontier"}, {"daybreak", "Daybreak Games", "daybreak"},
	{"nexusmods", "Nexus Mods", "nexusmods"}, {"neverwinter", "Neverwinter", "neverwinter"}, {"cityofheroes", "City of Heroes", "cityofheroes"},
	{"renegadex", "Renegade X", "renegadex"}, {"blur", "Blur", "blur"},
}

// Find returns a service by name, or nil.
func Find(name string) *Service {
	i := slices.IndexFunc(Services, func(s Service) bool { return s.Name == name })
	if i < 0 {
		return nil
	}
	return &Services[i]
}

// List is the name of its list among the downloaded ones. The "-" keeps it
// apart from your own.
func (s Service) List() string { return "cache-" + s.Name }

// URL is where its names come from.
func (s Service) URL() string {
	return "https://raw.githubusercontent.com/uklans/cache-domains/master/" + s.file + ".txt"
}

// Zone answers the cache's address for each name. They may be forgotten after a
// minute, so that devices are back on the internet soon when the cache fails.
func Zone(names []string, cache netip.Addr) []byte {
	var b bytes.Buffer
	b.WriteString("$TTL 60\n@ SOA localhost. nobody.invalid. 1 3600 600 86400 60\n@ NS localhost.\n")
	seen := map[string]bool{}
	for _, n := range names {
		// "*." in a list from cache-domains is for the names below only. Lists
		// are not trusted: what is not a name is left out.
		if bare := strings.TrimPrefix(n, "*."); !blocklists.ValidName(bare) || seen[n] {
			continue
		}
		seen[n] = true
		b.WriteString(n + " A " + cache.String() + "\n")
	}
	return b.Bytes()
}

// Traffic is what devices got, in bytes.
type Traffic struct {
	Hit  int64 `json:"hit"`  // from the cache
	Miss int64 `json:"miss"` // from the internet
}

// Count adds up lines of LanCache's log, by service. Devices choose parts of a
// line, so one that looks odd is left out, and services nobody knows are "other".
func Count(log []byte, into map[string]Traffic) {
	for line := range bytes.Lines(log) {
		// [steam] 10.0.0.2 / - - - [time] "GET /x HTTP/1.1" 200 1048576 "-" "agent" "HIT" "host" "-"
		s := strings.TrimSpace(string(line))
		name, rest, ok := strings.Cut(strings.TrimPrefix(s, "["), "] ")
		if !ok || !strings.HasPrefix(s, "[") {
			continue
		}
		// nginx writes a quote inside a value as \x22, so these are its own.
		q := strings.Split(rest, `"`)
		if len(q) != 13 {
			continue
		}
		f := strings.Fields(q[2])
		if len(f) != 2 || f[0] != "200" && f[0] != "206" {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil || n < 0 || n > 1<<40 {
			continue
		}
		if Find(name) == nil {
			name = "other"
		}
		t := into[name]
		if strings.HasPrefix(rest, "127.") && q[7] == "HIT" {
			continue // loading ahead what is there already saves nobody anything
		}
		if q[7] == "HIT" {
			t.Hit += n
		} else {
			t.Miss += n
		}
		into[name] = t
	}
}
