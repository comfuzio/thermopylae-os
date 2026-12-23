package packages

import (
	"os"
	"regexp"
	"strings"
	"sync"
)

// Release is what is new in one version, for people. All of it is plain text.
type Release struct {
	Version string  `json:"version"`
	Intro   string  `json:"intro,omitempty"`
	Groups  []Group `json:"groups"`
}

// Group is a list of changes of one kind: security, new, changed, fixed or
// removed. The kind is empty if the notes do not say it.
type Group struct {
	Kind  string   `json:"kind"`
	Items []string `json:"items"`
}

var (
	releaseLine = regexp.MustCompile(`^== ([0-9][0-9A-Za-z.]{0,30}) ==$`)
	kindLine    = regexp.MustCompile(`^(Security|New|Changed|Fixed|Removed):$`)
)

// Changelog reads what build/changelog wrote, newest version first. Text without
// the name of a version belongs to the one given.
func Changelog(text, version string) []Release {
	all := []Release{}
	kind, inItem := "", false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if m := releaseLine.FindStringSubmatch(l); m != nil {
			all, kind, inItem = append(all, Release{Version: m[1], Groups: []Group{}}), "", false
			continue
		}
		if l == "" {
			inItem = false
			continue
		}
		if len(all) == 0 {
			all = append(all, Release{Version: version, Groups: []Group{}})
		}
		r := &all[len(all)-1]
		if m := kindLine.FindStringSubmatch(l); m != nil {
			kind, inItem = strings.ToLower(m[1]), false
			continue
		}
		item, isItem := strings.CutPrefix(l, "- ")
		switch last := len(r.Groups) - 1; {
		case isItem && (last < 0 || r.Groups[last].Kind != kind):
			r.Groups = append(r.Groups, Group{Kind: kind, Items: []string{item}})
		case isItem:
			r.Groups[last].Items = append(r.Groups[last].Items, item)
		case inItem: // it goes on in the next line
			items := r.Groups[last].Items
			items[len(items)-1] += " " + l
		default:
			r.Intro = strings.TrimSpace(r.Intro + "\n" + l)
		}
		inItem = inItem || isItem
	}
	return all
}

// NewerThan leaves only what a router that runs this version does not have yet.
func NewerThan(all []Release, version string) []Release {
	newer := []Release{}
	for _, r := range all {
		if Compare(r.Version, version) > 0 {
			newer = append(newer, r)
		}
	}
	return newer
}

// History is what was new in the version that runs, and in those before it. It is
// in the image, so it needs no internet.
var History = sync.OnceValue(func() []Release {
	b, _ := os.ReadFile("/usr/share/thermopylae/changelog.txt")
	return Changelog(string(b), "")
})
