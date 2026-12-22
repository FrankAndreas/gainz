package people

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// Every code point against the table of Python's str.casefold (casefold.txt, written by testdata/dump_python.py: a
// code point and what it folds to, for those that change).
func TestCasefoldAsPython(t *testing.T) {
	raw, err := os.ReadFile("casefold.txt")
	if err != nil {
		t.Fatal(err)
	}
	python := map[rune]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var runes []rune
		for _, field := range strings.Fields(line) {
			n, err := strconv.ParseInt(field, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			runes = append(runes, rune(n))
		}
		python[runes[0]] = string(runes[1:])
	}
	if len(python) < 1000 {
		t.Fatalf("only %d folds in the file", len(python))
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue // surrogates: no text has them
		}
		want, changes := python[r]
		if !changes {
			want = string(r)
		}
		if got := casefold(string(r)); got != want {
			t.Errorf("casefold(%U) = %+q, want %+q", r, got, want)
		}
	}
}

func TestNameKey(t *testing.T) {
	// Python's whitespace has the separators U+001C..U+001F; a zero-width space is none
	for name, want := range map[string]string{
		" andreas ": "andreas", "\x1f Weiß\x1c\n": "weiss", "WEIẞ": "weiss", "Zoë 🌸": "zoë 🌸", "\u200bLena": "\u200blena",
	} {
		if got := nameKey(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
