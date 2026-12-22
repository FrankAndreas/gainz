package people

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// casefold.txt is Python's str.casefold (testdata/dump_python.py writes it): a line for each code point that changes,
// with what it becomes, in hex. Go has no full case folding without another module.
//
//go:embed casefold.txt
var casefoldTable string

var folds = sync.OnceValue(func() map[rune]string {
	table := map[rune]string{}
	for line := range strings.Lines(casefoldTable) {
		var from rune
		var to strings.Builder
		for i, field := range strings.Fields(line) {
			n, err := strconv.ParseInt(field, 16, 32)
			switch {
			case err != nil:
				panic("casefold.txt: " + err.Error())
			case i == 0:
				from = rune(n)
			default:
				to.WriteRune(rune(n))
			}
		}
		table[from] = to.String()
	}
	return table
})

// casefold is Python's str.casefold().
func casefold(s string) string {
	table := folds()
	var out strings.Builder
	for _, r := range s {
		if to, ok := table[r]; ok {
			out.WriteString(to)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// isSpace is Python's whitespace: Go's unicode.IsSpace lacks the separators U+001C..U+001F.
func isSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

// nameKey is what makes two names the same person's: case and surrounding spaces don't count.
func nameKey(name string) string { return casefold(strings.TrimFunc(name, isSpace)) }
