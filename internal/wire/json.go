// Package wire decodes JSON without losing duplicate or explicitly supplied keys.
package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Object uses JSON Pointers for explicit keys, including keys with null values.
type Object struct {
	Values       map[string]any
	ExplicitKeys map[string]bool
}

func Decode(r io.Reader) (Object, error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	obj := Object{ExplicitKeys: map[string]bool{}}
	value, err := read(d, "", obj.ExplicitKeys, 0)
	if err != nil {
		return Object{}, err
	}
	var ok bool
	if obj.Values, ok = value.(map[string]any); !ok {
		return Object{}, errors.New("expected JSON object")
	}
	if _, err := d.Token(); err != io.EOF {
		return Object{}, errors.New("trailing JSON data")
	}
	return obj, nil
}

func read(d *json.Decoder, path string, keys map[string]bool, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("JSON nesting exceeds 64")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	switch delim {
	case '{':
		object := map[string]any{}
		for d.More() {
			t, err = d.Token()
			if err != nil {
				return nil, err
			}
			k, ok := t.(string)
			if !ok {
				return nil, errors.New("invalid object key")
			}
			p := path + "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
			if keys[p] {
				return nil, fmt.Errorf("duplicate key %q", p)
			}
			keys[p] = true
			object[k], err = read(d, p, keys, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return object, err
	case '[':
		list := []any{}
		for d.More() {
			v, err := read(d, fmt.Sprintf("%s/%d", path, len(list)), keys, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = d.Token()
		return list, err
	default:
		return nil, errors.New("unexpected delimiter")
	}
}
