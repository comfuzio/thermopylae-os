package config

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Go reads a field name in any case, and even with ſ for s or K for k, and
// the last of two equal keys wins. Everyone else, the web interface included,
// reads names as they are written. A document that the two would read
// differently could show one thing and do another, so Exact refuses it.

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

// Exact checks that every field name of a configuration is spelled exactly as
// the reference has it, and that no object has a key twice.
func Exact(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return exact(d, reflect.TypeFor[Config](), "")
}

// Fields lists the path of every value a configuration can hold, as Exact
// names them: "networks[].dhcp.start", "containers[].env{}".
func Fields() []string {
	var out []string
	var walk func(t reflect.Type, at string)
	walk = func(t reflect.Type, at string) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch {
		case t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(textUnmarshaler):
			for name, f := range fieldsOf(t) {
				walk(f, join(at, name))
			}
		case t.Kind() == reflect.Slice:
			walk(t.Elem(), at+"[]")
		case t.Kind() == reflect.Map:
			walk(t.Elem(), at+"{}")
		default:
			out = append(out, at)
		}
	}
	walk(reflect.TypeFor[Config](), "")
	slices.Sort(out)
	return out
}

func join(at, name string) string {
	if at == "" {
		return name
	}
	return at + "." + name
}

// fieldsOf maps the JSON names of a struct's fields to their types.
func fieldsOf(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			for k, v := range fieldsOf(f.Type) {
				out[k] = v
			}
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}

// exact reads one value of type t (nil: of any type) at path at.
func exact(d *json.Decoder, t reflect.Type, at string) error {
	tok, err := d.Token()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[WireGuards]() && tok == json.Delim('{') {
		t = reflect.TypeFor[WireGuard]() // the one server of earlier versions
	}
	switch tok {
	case json.Delim('{'):
		var fields map[string]reflect.Type
		var elem reflect.Type
		switch {
		case t == nil:
		case t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(textUnmarshaler):
			fields = fieldsOf(t)
		case t.Kind() == reflect.Map:
			elem = t.Elem()
		}
		seen := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return fmt.Errorf("configuration: %w", err)
			}
			key := k.(string)
			where := join(at, key)
			if seen[key] {
				return fmt.Errorf("configuration: %q appears twice", where)
			}
			seen[key] = true
			next := elem
			if fields != nil {
				f, ok := fields[key]
				if !ok {
					return fmt.Errorf("configuration: unknown field %q (names are written exactly as in the reference, in small letters)", where)
				}
				next = f
			}
			if err := exact(d, next, where); err != nil {
				return err
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i := 0; d.More(); i++ {
			if err := exact(d, elem, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
		_, err = d.Token()
	}
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	return nil
}
