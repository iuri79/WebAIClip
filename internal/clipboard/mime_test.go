package clipboard

import (
	"reflect"
	"testing"
)

func TestTextCandidatesPriority(t *testing.T) {
	types := []string{
		"image/png",
		"text/html",
		"text/plain",
		"chromium/x-web-custom-data",
		"UTF8_STRING",
		"text/plain;charset=utf-8",
		"text/plain;charset=UTF-8",
		"STRING",
		"text/uri-list",
	}
	got := TextCandidates(types)
	want := []string{
		"text/plain;charset=utf-8",
		"text/plain;charset=UTF-8",
		"UTF8_STRING",
		"text/plain",
		"STRING",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TextCandidates() =\n  %#v\nexpected\n  %#v", got, want)
	}
}

func TestTextCandidatesNonTextOnly(t *testing.T) {
	types := []string{"image/png", "text/html", "text/uri-list", "application/octet-stream", "TIMESTAMP"}
	if got := TextCandidates(types); len(got) != 0 {
		t.Fatalf("expected no candidates, got %#v", got)
	}
}

func TestTextCandidatesCharsetVariants(t *testing.T) {
	types := []string{
		"text/plain; charset=ISO-8859-1",
		"text/plain; charset=US-ASCII",
		"text/plain; charset=\"utf-8\"",
	}
	got := TextCandidates(types)
	want := []string{
		`text/plain; charset="utf-8"`,
		"text/plain; charset=US-ASCII",
		"text/plain; charset=ISO-8859-1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("TextCandidates() = %#v, expected %#v", got, want)
	}
}

func TestTextCandidatesEmptyAndWhitespace(t *testing.T) {
	if got := TextCandidates(nil); len(got) != 0 {
		t.Fatalf("nil: %#v", got)
	}
	if got := TextCandidates([]string{"", "   ", "text/plain"}); !reflect.DeepEqual(got, []string{"text/plain"}) {
		t.Fatalf("got %#v", got)
	}
}
