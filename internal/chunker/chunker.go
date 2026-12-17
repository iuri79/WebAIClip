// Package chunker splits text into chunks without breaking Unicode characters.
//
// The counting unit is the grapheme cluster (extended grapheme cluster,
// UAX #29), which matches what the user perceives as one character. Thus
// combinations such as "e" + combining accent, emojis with modifiers/ZWJ,
// flags, and the CRLF pair are never split in half: when they do not fit in
// the current chunk, they are pushed whole to the next chunk.
package chunker

import (
	"strings"

	"github.com/rivo/uniseg"
)

// Split splits text into chunks with at most maxChars graphemes each. The
// concatenation of the chunks is always exactly equal to text: no byte is
// removed, normalized, or inserted. Empty text returns nil.
func Split(text string, maxChars int) []string {
	if maxChars < 1 {
		panic("chunker: maxChars must be >= 1")
	}
	if text == "" {
		return nil
	}

	var (
		chunks []string
		b      strings.Builder
		count  int
	)
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		if count == maxChars {
			chunks = append(chunks, b.String())
			b.Reset()
			count = 0
		}
		b.WriteString(g.Str())
		count++
	}
	if count > 0 {
		chunks = append(chunks, b.String())
	}
	return chunks
}

// Count returns the number of graphemes in text.
func Count(text string) int {
	n := 0
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		n++
	}
	return n
}
