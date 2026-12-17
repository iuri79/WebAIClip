package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitExample45002(t *testing.T) {
	text := strings.Repeat("a", 45002)
	chunks := Split(text, 15000)
	if len(chunks) != 4 {
		t.Fatalf("len(chunks) = %d, expected 4", len(chunks))
	}
	wantLens := []int{15000, 15000, 15000, 2}
	for i, want := range wantLens {
		if utf8.RuneCountInString(chunks[i]) != want {
			t.Errorf("chunk %d has %d characters, expected %d", i, utf8.RuneCountInString(chunks[i]), want)
		}
	}
	if got := strings.Join(chunks, ""); got != text {
		t.Error("chunk concatenation differs from the original text")
	}
}

func TestSplitExactMultiple(t *testing.T) {
	text := strings.Repeat("x", 30)
	chunks := Split(text, 10)
	if len(chunks) != 3 {
		t.Fatalf("len(chunks) = %d, expected 3", len(chunks))
	}
	for i, c := range chunks {
		if len(c) != 10 {
			t.Errorf("chunk %d has %d characters, expected 10", i, len(c))
		}
	}
}

func TestSplitShorterThanChunk(t *testing.T) {
	chunks := Split("abc", 10)
	if len(chunks) != 1 || chunks[0] != "abc" {
		t.Fatalf("Split = %#v, expected [\"abc\"]", chunks)
	}
}

func TestSplitEmpty(t *testing.T) {
	if got := Split("", 10); got != nil {
		t.Fatalf("Split(\"\") = %#v, expected nil", got)
	}
}

func TestSplitChunkSizeOne(t *testing.T) {
	// "é" may be composed (e + accent) or precomposed; "👩‍💻" is a single grapheme.
	composed := "é"
	emoji := "\U0001F469‍\U0001F4BB"
	text := "a" + composed + emoji + "b"
	chunks := Split(text, 1)
	want := []string{"a", composed, emoji, "b"}
	if len(chunks) != len(want) {
		t.Fatalf("len(chunks) = %d (%#v), expected %d", len(chunks), chunks, len(want))
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Errorf("chunk %d = %q, expected %q", i, chunks[i], want[i])
		}
	}
	if strings.Join(chunks, "") != text {
		t.Error("original text was not preserved")
	}
}

func TestSplitDoesNotBreakCombiningMark(t *testing.T) {
	// 3 graphemes: "a", "é", "b". With limit 2, the accent must stay with the "e".
	text := "aéb"
	chunks := Split(text, 2)
	want := []string{"aé", "b"}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %#v, expected %#v", chunks, want)
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Errorf("chunk %d = %q, expected %q", i, chunks[i], want[i])
		}
	}
}

func TestSplitKeepsCRLFAndEmojiSequencesTogether(t *testing.T) {
	flag := "\U0001F1E7\U0001F1F7"               // 🇧🇷 (two regional indicators)
	family := "\U0001F468‍\U0001F469‍\U0001F467" // 👨‍👩‍👧
	thumb := "\U0001F44D\U0001F3FD"              // 👍🏽 (tone + tone modifier)
	text := "ab\r\ncd" + flag + "ef" + family + "gh" + thumb
	chunks := Split(text, 3)
	joined := strings.Join(chunks, "")
	if joined != text {
		t.Fatalf("text not preserved:\n got %q\nwant %q", joined, text)
	}
	for i, c := range chunks {
		if n := Count(c); n > 3 {
			t.Errorf("chunk %d has %d graphemes: %q", i, n, c)
		}
	}
	// No chunk may end with \r without its matching \n, nor start
	// with \n separated from its preceding \r.
	for i, c := range chunks {
		if strings.HasSuffix(c, "\r") {
			t.Errorf("chunk %d ends with isolated CR: %q", i, c)
		}
		if strings.HasPrefix(c, "\n") && (i == 0 || !strings.HasSuffix(chunks[i-1], "\r")) {
			t.Errorf("chunk %d starts with LF separated from CR: %q", i, c)
		}
	}
	// "ab\r\n" = 3 graphemes -> first chunk must be exactly that.
	if chunks[0] != "ab\r\n" {
		t.Errorf("chunk 0 = %q, expected %q", chunks[0], "ab\r\n")
	}
}

func TestSplitPreservesWhitespaceAndSpecialChars(t *testing.T) {
	text := "  line 1\twith tab\n\nline 2   NBSP \r\n end  "
	chunks := Split(text, 7)
	if strings.Join(chunks, "") != text {
		t.Fatalf("spaces/line breaks were altered: %q", strings.Join(chunks, ""))
	}
	for i, c := range chunks {
		if c == "" {
			t.Errorf("chunk %d is empty", i)
		}
		if n := Count(c); n > 7 {
			t.Errorf("chunk %d has %d graphemes (limit 7)", i, n)
		}
	}
}

func TestSplitPositionsEveryBoundary(t *testing.T) {
	// Property: for every chunk size from 1 up to the total, the split
	// preserves the text and chunks have at most the limit.
	text := "Hello, world! 😀 é \r\n 🇧🇷 👨‍👩‍👧 end."
	total := Count(text)
	for limit := 1; limit <= total+2; limit++ {
		chunks := Split(text, limit)
		if strings.Join(chunks, "") != text {
			t.Fatalf("limit %d: text altered", limit)
		}
		for i, c := range chunks {
			if c == "" {
				t.Fatalf("limit %d: chunk %d is empty", limit, i)
			}
			if n := Count(c); n > limit {
				t.Fatalf("limit %d: chunk %d has %d graphemes", limit, i, n)
			}
		}
	}
}

func TestCount(t *testing.T) {
	cases := map[string]int{
		"":                      0,
		"abc":                   3,
		"é":                    1,
		"\r\n":                  1,
		"\U0001F469‍\U0001F4BB": 1,
		"\U0001F1E7\U0001F1F7":  1,
		"a\nb":                  3,
	}
	for text, want := range cases {
		if got := Count(text); got != want {
			t.Errorf("Count(%q) = %d, expected %d", text, got, want)
		}
	}
}

func TestSplitPanicsOnInvalidMax(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for maxChars <= 0")
		}
	}()
	Split("abc", 0)
}
