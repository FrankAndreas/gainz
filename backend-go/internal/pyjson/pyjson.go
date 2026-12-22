// Package pyjson writes JSON as Python's json module does, so that the files in data/ look the same whichever backend
// wrote them: every character beyond ASCII as \uXXXX, floats as repr writes them, and the layout of indent=2.
package pyjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Quote is json.dumps(s): in double quotes, everything beyond the printable ASCII escaped (DEL too).
func Quote(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			out.WriteString(`\"`)
		case r == '\\':
			out.WriteString(`\\`)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case r == '\b':
			out.WriteString(`\b`)
		case r == '\f':
			out.WriteString(`\f`)
		case r >= ' ' && r <= '~':
			out.WriteRune(r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	out.WriteByte('"')
	return out.String()
}

// Float is repr(f): the shortest digits that give f back, with an exponent below 1e-4 and from 1e16 on, and ".0" after
// a whole number. Infinity and NaN are "inf", "-inf" and "nan", which are no JSON.
func Float(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	scientific := strconv.FormatFloat(f, 'e', -1, 64)
	exponent, _ := strconv.Atoi(scientific[strings.IndexByte(scientific, 'e')+1:])
	if exponent < -4 || exponent >= 16 {
		return scientific
	}
	plain := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(plain, ".") {
		plain += ".0"
	}
	return plain
}

// Indent is json.dump(json.loads(raw), indent=2): keys keep their order (of a repeated one the last value counts, at
// the first one's place), strings and numbers are written Python's way, and there is no newline at the end. It is an
// error when raw isn't one JSON value in UTF-8, or has a number too large for a float.
func Indent(raw []byte) ([]byte, error) {
	if !Valid(raw) {
		return nil, errors.New("pyjson: not JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var out bytes.Buffer
	value, err := read(decoder)
	if err != nil {
		return nil, err
	}
	write(&out, value, 0)
	return out.Bytes(), nil
}

// Valid tells whether raw is one JSON value in UTF-8.
func Valid(raw []byte) bool { return utf8.Valid(raw) && json.Valid(raw) }

type object struct {
	keys   []string
	values map[string]any
}

// read is the next value: an *object, a []any, or the text a scalar is written as.
func read(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch t := token.(type) {
	case json.Delim:
		if t == '{' {
			o := &object{values: map[string]any{}}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				value, err := read(decoder)
				if err != nil {
					return nil, err
				}
				name := key.(string) // json.Valid: an object's keys are strings
				if _, seen := o.values[name]; !seen {
					o.keys = append(o.keys, name)
				}
				o.values[name] = value
			}
			_, err := decoder.Token() // the closing brace
			return o, err
		}
		list := []any{}
		for decoder.More() {
			value, err := read(decoder)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		_, err := decoder.Token() // the closing bracket
		return list, err
	case string:
		return Quote(t), nil
	case json.Number:
		return number(string(t))
	case bool:
		return strconv.FormatBool(t), nil
	}
	return "null", nil
}

// number writes a JSON number as Python does: with a fraction or an exponent it is a float, else a whole number of any
// size.
func number(text string) (string, error) {
	if !strings.ContainsAny(text, ".eE") {
		if text == "-0" {
			return "0", nil
		}
		return text, nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return "", fmt.Errorf("pyjson: %w", err)
	}
	return Float(f), nil
}

func write(out *bytes.Buffer, value any, depth int) {
	switch v := value.(type) {
	case *object:
		members(out, '{', '}', len(v.keys), depth, func(i int) {
			out.WriteString(Quote(v.keys[i]))
			out.WriteString(": ")
			write(out, v.values[v.keys[i]], depth+1)
		})
	case []any:
		members(out, '[', ']', len(v), depth, func(i int) { write(out, v[i], depth+1) })
	case string:
		out.WriteString(v)
	}
}

// members writes an object's or a list's n members, one to a line; none at all stay "{}" or "[]".
func members(out *bytes.Buffer, open, closing byte, n, depth int, member func(int)) {
	out.WriteByte(open)
	for i := range n {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString("\n" + strings.Repeat("  ", depth+1))
		member(i)
	}
	if n > 0 {
		out.WriteString("\n" + strings.Repeat("  ", depth))
	}
	out.WriteByte(closing)
}
