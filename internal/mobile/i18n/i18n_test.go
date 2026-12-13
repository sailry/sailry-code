package i18n

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func TestCatalogs(t *testing.T) {
	if !slices.Contains(languages, "en") || !slices.Contains(languages, "zh-CN") {
		t.Fatalf("missing a supported language: %v", languages)
	}
	source := map[string]bool{}
	for _, tag := range languages {
		data, err := files.ReadFile("locales/" + tag + ".json")
		if err != nil || !json.Valid(data) {
			t.Fatalf("invalid %s catalog: %v", tag, err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			t.Fatalf("%s: expected an object", tag)
		}
		seen := map[string]bool{}
		for dec.More() {
			tok, err := dec.Token()
			key, ok := tok.(string)
			if err != nil || !ok || key == "" || seen[key] {
				t.Fatalf("%s: invalid or duplicate key %q", tag, key)
			}
			seen[key] = true
			var text string
			if err := dec.Decode(&text); err != nil || strings.TrimSpace(text) == "" {
				t.Fatalf("%s: invalid or empty message %q", tag, key)
			}
			if tag == messages.Source() {
				source[key] = true
				if strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
					t.Errorf("%s: expected English source text for %q", tag, key)
				}
			}
			// Check authored copy only. Standalone separators, host labels
			// and values supplied at run time keep their original bytes.
			s := strings.TrimSpace(text)
			trimmed := strings.TrimRightFunc(s, func(r rune) bool {
				return r == '…' || unicode.Is(unicode.Terminal_Punctuation, r)
			})
			if trimmed != "" && trimmed != s {
				t.Errorf("%s: remove trailing punctuation from %q", tag, key)
			}
			msg, resolved, ok := messages.Message(tag, key)
			if !ok || resolved != tag || msg.String() != text {
				t.Errorf("%s: missing or invalid message %q", tag, key)
				continue
			}
			en, _, ok := messages.Message(messages.Source(), key)
			if !ok || !slices.Equal(en.Args(), msg.Args()) {
				t.Errorf("%s: message %q does not match the source arguments", tag, key)
			}
		}
		for key := range source {
			if !seen[key] {
				t.Errorf("%s: missing %q", tag, key)
			}
		}
	}
}

func TestLanguageChangesAndHostLabels(t *testing.T) {
	defer Set("en")
	name := Key("color_sail_blue")
	display := map[string]any{"label": "Keep this!", "locales": map[string]any{"en-US": "English label", "zh": "Localized label"}}
	Set("en-GB")
	initial := name.Text()
	if initial != "Sail blue" || Label(display) != "English label" {
		t.Fatal("regional English did not use the source language")
	}
	for _, tag := range []string{"zh", "zh-CN", "zh-Hans-CN"} {
		Set(tag)
		if name.Text() == initial || Label(display) != "Localized label" {
			t.Fatalf("%s: retained the previous language", tag)
		}
	}
	Set("fr-FR")
	if name.Text() != initial || Label(map[string]any{"label": "Keep this!"}) != "Keep this!" || Label(nil) != "" {
		t.Fatal("unknown languages must fall back to English without changing user text")
	}
}

func TestEnglishMessageFormatting(t *testing.T) {
	if Count("git_file_count", 1) != "1 file" || Count("git_file_count", 2) != "2 files" ||
		Count("activity_searches", 0) != "0 searches" || Count("channel_model_count", 1) != "1 model" {
		t.Fatal("incorrect plural form")
	}
	const file = "copy {1} 50%!.md"
	if With("attachment_preview_name", "file", file) != "Preview "+file {
		t.Fatal("file name was formatted as a message")
	}
	if !Matches("demo_hi", "hi") || Matches("demo_hi", "goodbye") {
		t.Fatal("unexpected greeting match")
	}
}

func TestCountsFollowTheCurrentLanguage(t *testing.T) {
	defer Set("en")
	for _, tag := range []string{"en", "zh-CN", "en"} {
		Set(tag)
		for _, n := range []int{1, 2, 1, 32, 33, 600} {
			want := messages.Format(tag, "activity_read_files", map[string]any{"count": n})
			if got := Count("activity_read_files", n); got != want {
				t.Fatalf("%s, %d: got %q, want %q", tag, n, got, want)
			}
		}
	}
}
