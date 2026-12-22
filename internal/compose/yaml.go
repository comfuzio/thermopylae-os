// Package compose turns the common part of a compose file into containers for
// the configuration. What would be unsafe on a router, or cannot be done here,
// is refused by name, and what is left out is said. SPDX-License-Identifier: AGPL-3.0-or-later
package compose

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The YAML that compose files use, and no more: block mappings and lists,
// plain and quoted scalars, and short lists and mappings in brackets. Anchors
// and text blocks (| and >) are refused. Scalars stay strings.

type line struct {
	no     int // from 1
	indent int
	text   string
}

// Map keeps its keys in the order of the file.
type Map struct {
	Keys   []string
	Values map[string]any
}

func (m *Map) Get(k string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.Values[k]
	return v, ok
}

func (m *Map) set(k string, v any) error {
	if _, dup := m.Values[k]; dup {
		return fmt.Errorf("%q appears twice", k)
	}
	m.Keys = append(m.Keys, k)
	m.Values[k] = v
	return nil
}

func newMap() *Map { return &Map{Values: map[string]any{}} }

// parseYAML reads one document.
func parseYAML(src string) (any, error) {
	var ls []line
	for i, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		text := strings.TrimRight(stripComment(raw), " \t")
		trimmed := strings.TrimLeft(text, " ")
		if trimmed == "" || (i == 0 || len(ls) == 0) && trimmed == "---" {
			continue
		}
		if trimmed == "---" || trimmed == "..." {
			return nil, fmt.Errorf("line %d: only one document is supported", i+1)
		}
		if strings.HasPrefix(trimmed, "\t") {
			return nil, fmt.Errorf("line %d: tabs are not allowed for indenting", i+1)
		}
		ls = append(ls, line{i + 1, len(text) - len(trimmed), trimmed})
	}
	if len(ls) == 0 {
		return nil, errors.New("the file is empty")
	}
	p := &parser{ls: ls}
	v, err := p.block(ls[0].indent)
	if err == nil && p.i < len(p.ls) {
		err = fmt.Errorf("line %d: the indentation does not fit", p.ls[p.i].no)
	}
	return v, err
}

// stripComment removes a comment that starts outside quotes.
func stripComment(s string) string {
	var q rune
	for i, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			if i == 0 || strings.ContainsRune(" \t:-[{,", rune(s[i-1])) {
				q = r
			}
		case r == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

type parser struct {
	ls []line
	i  int
}

func (p *parser) block(indent int) (any, error) {
	if p.i >= len(p.ls) {
		return "", nil
	}
	if l := p.ls[p.i]; l.text == "-" || strings.HasPrefix(l.text, "- ") {
		return p.list(indent)
	}
	return p.mapping(indent)
}

func (p *parser) list(indent int) (any, error) {
	var out []any
	for p.i < len(p.ls) {
		l := p.ls[p.i]
		if l.indent < indent {
			break
		}
		if l.indent > indent {
			return nil, fmt.Errorf("line %d: the indentation does not fit", l.no)
		}
		if !(l.text == "-" || strings.HasPrefix(l.text, "- ")) {
			break // the next key of the mapping around it
		}
		rest := strings.TrimLeft(strings.TrimPrefix(l.text, "-"), " ")
		if rest == "" {
			p.i++
			if p.i < len(p.ls) && p.ls[p.i].indent > indent {
				v, err := p.block(p.ls[p.i].indent)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			} else {
				out = append(out, "")
			}
			continue
		}
		if _, _, ok := splitKey(rest); ok && !strings.HasPrefix(rest, "[") && !strings.HasPrefix(rest, "{") && !quoted(rest) {
			// "- key: value" starts a mapping at the column of "key".
			p.ls[p.i] = line{l.no, l.indent + len(l.text) - len(rest), rest}
			v, err := p.mapping(p.ls[p.i].indent)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		v, err := scalar(rest, l.no)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.i++
	}
	return out, nil
}

func quoted(s string) bool {
	return strings.HasPrefix(s, `"`) || strings.HasPrefix(s, "'") && !strings.Contains(s, "':")
}

func (p *parser) mapping(indent int) (any, error) {
	m := newMap()
	for p.i < len(p.ls) {
		l := p.ls[p.i]
		if l.indent < indent {
			break
		}
		if l.indent > indent {
			return nil, fmt.Errorf("line %d: the indentation does not fit", l.no)
		}
		k, rest, ok := splitKey(l.text)
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"name: value\"", l.no)
		}
		key, err := scalar(k, l.no)
		if err != nil {
			return nil, err
		}
		ks, _ := key.(string)
		if ks == "<<" {
			return nil, fmt.Errorf("line %d: merging with << is not supported", l.no)
		}
		p.i++
		var v any = ""
		if rest != "" {
			if v, err = scalar(rest, l.no); err != nil {
				return nil, err
			}
		} else if p.i < len(p.ls) {
			next := p.ls[p.i]
			if next.indent > indent || next.indent == indent && (next.text == "-" || strings.HasPrefix(next.text, "- ")) {
				if v, err = p.block(next.indent); err != nil {
					return nil, err
				}
			}
		}
		if err := m.set(ks, v); err != nil {
			return nil, fmt.Errorf("line %d: %w", l.no, err)
		}
	}
	return m, nil
}

// splitKey finds "key: value" or "key:", with the colon outside quotes.
func splitKey(s string) (key, rest string, ok bool) {
	var q rune
	for i, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case (r == '"' || r == '\'') && i == 0:
			q = r
		case r == '[' || r == '{':
			if i == 0 {
				return "", "", false
			}
		case r == ':' && (i+1 == len(s) || s[i+1] == ' '):
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
		}
	}
	return "", "", false
}

func scalar(s string, no int) (any, error) {
	switch {
	case s == "":
		return "", nil
	case strings.HasPrefix(s, "&") || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "!"):
		return nil, fmt.Errorf("line %d: anchors, aliases and tags are not supported", no)
	case s == "|" || s == ">" || strings.HasPrefix(s, "|") && len(s) <= 3 || strings.HasPrefix(s, ">") && len(s) <= 3:
		return nil, fmt.Errorf("line %d: text blocks (| and >) are not supported, please write the text on one line", no)
	case strings.HasPrefix(s, `"`):
		if !strings.HasSuffix(s, `"`) || len(s) < 2 {
			return nil, fmt.Errorf("line %d: a quote is not closed", no)
		}
		v, err := strconv.Unquote(s)
		if err != nil {
			return nil, fmt.Errorf("line %d: %s is not a valid quoted text", no, s)
		}
		return v, nil
	case strings.HasPrefix(s, "'"):
		if !strings.HasSuffix(s, "'") || len(s) < 2 {
			return nil, fmt.Errorf("line %d: a quote is not closed", no)
		}
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	case strings.HasPrefix(s, "["):
		if !strings.HasSuffix(s, "]") {
			return nil, fmt.Errorf("line %d: lists in brackets must end on the same line", no)
		}
		var out []any
		for _, part := range splitFlow(s[1 : len(s)-1]) {
			v, err := scalar(part, no)
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(part, "[") || strings.HasPrefix(part, "{") {
				return nil, fmt.Errorf("line %d: lists inside lists in brackets are not supported", no)
			}
			out = append(out, v)
		}
		return out, nil
	case strings.HasPrefix(s, "{"):
		if !strings.HasSuffix(s, "}") {
			return nil, fmt.Errorf("line %d: mappings in braces must end on the same line", no)
		}
		m := newMap()
		for _, part := range splitFlow(s[1 : len(s)-1]) {
			k, v, ok := splitKey(part)
			if !ok {
				k, v, ok = strings.Cut(part, ":")
				k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			}
			if !ok {
				return nil, fmt.Errorf("line %d: expected name: value in braces", no)
			}
			kv, err := scalar(k, no)
			if err != nil {
				return nil, err
			}
			vv, err := scalar(v, no)
			if err != nil {
				return nil, err
			}
			ks, _ := kv.(string)
			if err := m.set(ks, vv); err != nil {
				return nil, fmt.Errorf("line %d: %w", no, err)
			}
		}
		return m, nil
	}
	return s, nil
}

// splitFlow splits at commas outside quotes and brackets.
func splitFlow(s string) []string {
	var out []string
	var q rune
	depth, start := 0, 0
	for i, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			q = r
		case r == '[' || r == '{':
			depth++
		case r == ']' || r == '}':
			depth--
		case r == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if last := strings.TrimSpace(s[start:]); last != "" || len(out) > 0 {
		out = append(out, last)
	}
	return out
}
