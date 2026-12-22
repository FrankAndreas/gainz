package pyjson_test

import (
	"math"
	"testing"

	"github.com/frankandreas/gainz/backend-go/internal/pyjson"
)

func TestQuoteIsJSONDumpsOfAString(t *testing.T) {
	for in, want := range map[string]string{
		"Müller \"x\" 😀":      `"M\u00fcller \"x\" \ud83d\ude00"`,
		"plain <&>/":          `"plain <&>/"`,
		"a\\b":                `"a\\b"`,
		"\n\r\t\b\f\x01\x1f ": `"\n\r\t\b\f\u0001\u001f "`,
		"~\x7f":               `"~\u007f"`,
		"\u2028\uffff":        `"\u2028\uffff"`,
		"":                    `""`,
	} {
		if got := pyjson.Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
}

// The wanted texts are Python's repr of the same numbers.
func TestFloatIsPythonsRepr(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{20, "20.0"}, {2.5, "2.5"}, {0.1, "0.1"}, {1e16, "1e+16"}, {0.0001, "0.0001"}, {0.00001, "1e-05"},
		{0, "0.0"}, {math.Copysign(0, -1), "-0.0"}, {-2.5, "-2.5"}, {1e15, "1000000000000000.0"},
		{9999999999999998, "9999999999999998.0"}, {123456789.125, "123456789.125"}, {1.5e-7, "1.5e-07"},
		{1e22, "1e+22"}, {1e100, "1e+100"}, {5e-324, "5e-324"},
		{math.Inf(1), "inf"}, {math.Inf(-1), "-inf"}, {math.NaN(), "nan"},
	} {
		if got := pyjson.Float(c.in); got != c.want {
			t.Errorf("Float(%v) = %s, want %s", c.in, got, c.want)
		}
	}
}

// The wanted texts are Python's json.dumps(json.loads(in), indent=2).
func TestIndentIsJSONDumpWithAnIndentOfTwo(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"a":[],"b":{"c":1}}`, "{\n  \"a\": [],\n  \"b\": {\n    \"c\": 1\n  }\n}"},
		{
			`{"a":{},"b":[[],[1,[{}]]],"c":"Müller \"x\" 😀` + "\x7f" + `\u0001<>&\u2028\/","d":null,"e":true}`,
			"{\n  \"a\": {},\n  \"b\": [\n    [],\n    [\n      1,\n      [\n        {}\n      ]\n    ]\n  ],\n" +
				"  \"c\": \"M\\u00fcller \\\"x\\\" \\ud83d\\ude00\\u007f\\u0001<>&\\u2028/\",\n  \"d\": null,\n  \"e\": true\n}",
		},
		// Whole numbers stay as they are, the others are written as repr does
		{` [1.50, 1E3, -0, -0.0, 2e-7, 20.0, 12345678901234567890, false] `,
			"[\n  1.5,\n  1000.0,\n  0,\n  -0.0,\n  2e-07,\n  20.0,\n  12345678901234567890,\n  false\n]"},
		// Of a key that comes twice the last value counts, at the first one's place
		{`{"a":1,"b":2,"a":3}`, "{\n  \"a\": 3,\n  \"b\": 2\n}"},
		{`"x"`, `"x"`},
		{`{}`, `{}`},
	} {
		got, err := pyjson.Indent([]byte(c.in))
		if err != nil || string(got) != c.want {
			t.Errorf("Indent(%s) = %q, %v, want %q", c.in, got, err, c.want)
		}
	}
}

func TestIndentRefusesWhatIsNoJSON(t *testing.T) {
	// 1e400: Python reads it as infinity, which isn't JSON when written back
	for _, in := range []string{"", "{", `{"a":1} {}`, `[1,]`, "NaN", "\ufeff{}", "\"\xff\"", "[1e400]"} {
		if got, err := pyjson.Indent([]byte(in)); err == nil {
			t.Errorf("Indent(%q) = %q, want an error", in, got)
		}
	}
}

func TestAnObjectKeepsItsOrderAndWhatItHolds(t *testing.T) {
	value, err := pyjson.Decode([]byte(`{"b": 1.50, "a": "ü", "c": [null, true]}`))
	if err != nil {
		t.Fatal(err)
	}
	o := value.(*pyjson.Object)
	o.Set("a", "x")
	o.Set("d", 7)
	if got, ok := o.Get("a"); !ok || got != "x" || o.Len() != 4 {
		t.Errorf("a %v %v, %d keys", got, ok, o.Len())
	}
	got, err := pyjson.Encode(o)
	want := "{\n  \"b\": 1.5,\n  \"a\": \"x\",\n  \"c\": [\n    null,\n    true\n  ],\n  \"d\": 7\n}"
	if err != nil || string(got) != want {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := pyjson.Encode(1.5); err == nil {
		t.Error("a float64 is written")
	}
}
