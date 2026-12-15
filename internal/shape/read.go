package shape

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

type Mode int

const (
	Single Mode = iota
	Samples
	NDJSON
)

// Read calls accept for each complete sample. NDJSON retains one record at a time.
// Do not include the decoder's offending value in errors: responses may be sensitive.
func Read(r io.Reader, mode Mode, accept func(any)) error {
	return read(r, mode, nil, accept)
}

// Read aggregates untagged samples without retaining their object graphs.
// Ignore the destination when an error is returned.
func (n *Node) Read(r io.Reader, mode Mode, tag string) error {
	if tag != "" {
		return Read(r, mode, func(v any) { n.Observe(v, tag) })
	}
	return read(r, mode, n, nil)
}

func read(r io.Reader, mode Mode, dst *Node, accept func(any)) error {
	br := bufio.NewReader(r)
	if bom, _ := br.Peek(3); bytes.Equal(bom, []byte{0xef, 0xbb, 0xbf}) {
		br.Discard(3)
	}
	if mode == NDJSON {
		count := 0
		for line := 1; ; line++ {
			data, err := br.ReadBytes('\n')
			if err != nil && err != io.EOF {
				return err
			}
			if len(bytes.Trim(data, " \t\r\n")) != 0 {
				if e := decode(data, Single, dst, accept); e != nil {
					return fmt.Errorf("line %d: %w", line, e)
				}
				count++
			}
			if err == io.EOF {
				break
			}
		}
		if count == 0 {
			return errors.New("no NDJSON samples")
		}
		return nil
	}
	data, err := io.ReadAll(br)
	if err != nil {
		return err
	}
	return decode(data, mode, dst, accept)
}

func decode(data []byte, mode Mode, dst *Node, accept func(any)) error {
	if !utf8.Valid(data) {
		return errors.New("input is not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if mode == Samples {
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return errors.New("expected an array of samples")
		}
		if !d.More() {
			return errors.New("expected at least one sample")
		}
		for d.More() {
			v, err := value(d, 0, dst)
			if err != nil {
				return err
			}
			if accept != nil {
				accept(v)
			}
		}
		if _, err := d.Token(); err != nil {
			return invalid(d)
		}
	} else {
		v, err := value(d, 0, dst)
		if err != nil {
			return err
		}
		if accept != nil {
			accept(v)
		}
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("trailing content near byte %d", d.InputOffset())
	}
	return nil
}

func invalid(d *json.Decoder) error {
	return fmt.Errorf("invalid JSON near byte %d", d.InputOffset())
}

// A token walk catches duplicates before a map decoder would silently overwrite them.
func value(d *json.Decoder, depth int, dst *Node) (any, error) {
	if depth > 256 {
		return nil, errors.New("maximum JSON depth (256) exceeded")
	}
	tok, err := d.Token()
	if err != nil {
		return nil, invalid(d)
	}
	switch tok {
	case json.Delim('{'):
		var m map[string]any
		var obj *object
		if dst != nil {
			obj = dst.object("")
		} else {
			m = make(map[string]any)
		}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok {
				return nil, invalid(d)
			}
			var child *Node
			_, exists := m[key]
			if obj != nil {
				child = obj.field(key)
				// Field nodes belong to one parent. Its ordinal increments
				// once per object, even for objects inside the same array.
				exists = child.lastParent == obj.n
				child.lastParent = obj.n
			}
			if exists {
				return nil, fmt.Errorf("duplicate key near byte %d", d.InputOffset())
			}
			v, err := value(d, depth+1, child)
			if err != nil {
				return nil, err
			}
			if m != nil {
				m[key] = v
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, invalid(d)
		}
		return m, nil
	case json.Delim('['):
		var items []any
		if dst != nil {
			dst.count("array")
		}
		for d.More() {
			var child *Node
			if dst != nil {
				child = dst.element()
			}
			v, err := value(d, depth+1, child)
			if err != nil {
				return nil, err
			}
			if dst == nil {
				items = append(items, v)
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, invalid(d)
		}
		return items, nil
	default:
		if _, delimiter := tok.(json.Delim); delimiter {
			return nil, invalid(d)
		}
		if dst != nil {
			dst.Observe(tok, "")
		}
		return tok, nil
	}
}
