package gamecache

// Programs that fill the cache before somebody wants a game. They pretend to be
// a launcher and throw away what they get. All are by Tim Pilius (MIT):
// github.com/tpill90. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Game is one to load ahead. Its name may be missing: only the ID counts.
type Game struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Preloader is the program for one service.
type Preloader struct {
	Name  string // the service, as in Services
	Image string
	// Folder is where it keeps the chosen games, and its login.
	Folder string
	// Account is the file with its login. Empty: it needs none.
	Account string
	// What it can load besides the chosen games, and its option for that.
	What map[string]string
	// Games to choose from, if there is a fixed list of them.
	Games []Game
	id    *regexp.Regexp
}

// Chosen loads the chosen games.
const Chosen = "chosen"

var Preloaders = []Preloader{
	{Name: "steam", Image: "docker.io/tpill90/steam-lancache-prefill:latest", Folder: "/Config", Account: "account.config",
		What: map[string]string{Chosen: "", "recent": "--recent", "bought": "--recently-purchased", "all": "--all"}, id: regexp.MustCompile(`^[1-9][0-9]{0,8}$`)},
	{Name: "epicgames", Image: "docker.io/tpill90/epic-lancache-prefill:latest", Folder: "/Config", Account: "userAccount.json",
		What: map[string]string{Chosen: "", "all": "--all"}, id: regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)},
	{Name: "blizzard", Image: "docker.io/tpill90/battlenet-lancache-prefill:latest", Folder: "/app/Config",
		What: map[string]string{Chosen: ""}, id: regexp.MustCompile(`^[a-z0-9_]{1,24}$`), Games: []Game{
			{"auks", "Call of Duty"}, {"viper", "Call of Duty: Black Ops 4"}, {"btlr", "Call of Duty: Black Ops 6"}, {"zeus", "Call of Duty: Black Ops Cold War"},
			{"odin", "Call of Duty: Modern Warfare (2019)"}, {"nina", "Call of Duty: Modern Warfare II"}, {"pinta", "Call of Duty: Modern Warfare III"},
			{"lazr", "Call of Duty: Modern Warfare 2 Remastered"}, {"fore", "Call of Duty: Vanguard"}, {"wlby", "Crash Bandicoot 4"}, {"aqua", "Avowed"},
			{"rtro", "Blizzard Arcade Collection"}, {"drtl", "Diablo"}, {"osi", "Diablo II: Resurrected"}, {"d3", "Diablo III"}, {"fenris", "Diablo IV"}, {"anbs", "Diablo Immortal"},
			{"hsb", "Hearthstone"}, {"hero", "Heroes of the Storm"}, {"pro", "Overwatch 2"}, {"scor", "Sea of Thieves"}, {"s1", "StarCraft Remastered"}, {"s2", "StarCraft II"},
			{"w1r", "Warcraft I: Remastered"}, {"w2bn", "Warcraft II: Battle.net Edition"}, {"w2r", "Warcraft II: Remastered"}, {"w3", "Warcraft III: Reforged"}, {"gryphon", "Warcraft Rumble"},
			{"wow", "World of Warcraft"}, {"wow_classic", "World of Warcraft Classic"}, {"wow_classic_era", "World of Warcraft Classic Era"},
		}},
}

// FindPreloader returns the program for a service, or nil.
func FindPreloader(name string) *Preloader {
	i := slices.IndexFunc(Preloaders, func(p Preloader) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &Preloaders[i]
}

// MostGames is how many may be chosen for one service.
const MostGames = 2000

// Check refuses games that the program would not understand.
func (p *Preloader) Check(games []Game) error {
	if len(games) > MostGames {
		return fmt.Errorf("at most %d games", MostGames)
	}
	seen := map[string]bool{}
	for _, g := range games {
		known := p.Games == nil || slices.ContainsFunc(p.Games, func(x Game) bool { return x.ID == g.ID })
		if !p.id.MatchString(g.ID) || !known || seen[g.ID] {
			return fmt.Errorf("%q is not the ID of a game, or is there twice", g.ID)
		}
		if len(g.Name) > 200 {
			return fmt.Errorf("the name of game %s is too long", g.ID)
		}
		seen[g.ID] = true
	}
	return nil
}

// SelectedFile is the file in Folder with the chosen games.
const SelectedFile = "selectedAppsToPrefill.json"

// Selected is what goes into SelectedFile.
func (p *Preloader) Selected(games []Game) []byte {
	ids := make([]any, 0, len(games))
	for _, g := range games {
		if n, err := strconv.ParseUint(g.ID, 10, 32); err == nil && p.Name == "steam" {
			ids = append(ids, n) // Steam's are numbers
		} else {
			ids = append(ids, g.ID)
		}
	}
	b, _ := json.Marshal(ids)
	return b
}

// ReadSelected reads SelectedFile. What is no ID is left out.
func (p *Preloader) ReadSelected(b []byte) (games []Game) {
	var ids []json.RawMessage
	json.Unmarshal(b, &ids)
	for _, raw := range ids {
		if g := (Game{ID: strings.Trim(string(raw), `"`)}); p.Check(append(slices.Clone(games), g)) == nil {
			games = append(games, g)
		}
	}
	return games
}

// PreloadRun is the summary that all of them write at their end.
type PreloadRun struct {
	Games  int    `json:"games"`
	Failed int    `json:"failed"`
	Size   string `json:"size"` // as they write it, e.g. "1.9 GB"
}

var totals = regexp.MustCompile(`Prefilled (\d+) apps totaling (\d[\d.,]* ?[A-Za-z]{1,5}) in `)

// Summary finds it in what they wrote, or returns nil.
func Summary(out string) *PreloadRun {
	m := totals.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	r := &PreloadRun{Size: m[2]}
	r.Games, _ = strconv.Atoi(m[1])
	// A small table: names, a line, numbers. "Failed" is only there if any did.
	column := -1
	for line := range strings.Lines(out[strings.Index(out, m[0]):]) {
		cells := strings.Split(line, "│")
		if column < 0 {
			column = slices.IndexFunc(cells, func(c string) bool { return strings.TrimSpace(c) == "Failed" })
		} else if column < len(cells) {
			if n, err := strconv.Atoi(strings.TrimSpace(cells[column])); err == nil {
				r.Failed = n
				break
			}
		}
	}
	return r
}

var (
	colours = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	bad     = regexp.MustCompile(`(?i)exception|error|unable|fail|denied|timed out|expired|invalid`)
)

// Trouble is the line that says best why a run did not come to its end.
func Trouble(out string) string {
	first, last := "", ""
	for line := range strings.Lines(colours.ReplaceAllString(out, "")) {
		line = strings.ToValidUTF8(strings.Join(strings.Fields(line), " "), "")
		if !strings.ContainsAny(line, "aeiou") || strings.HasPrefix(line, "at ") {
			continue // where in the program it happened helps nobody here
		}
		if first == "" && bad.MatchString(line) {
			first = line
		}
		last = line
	}
	if first != "" {
		last = first
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:300])
	}
	return last
}
