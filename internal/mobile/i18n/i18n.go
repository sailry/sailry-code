// Package i18n provides mobile messages without consulting the UI thread
// from background workers. MyGo caches each formatted static message.
package i18n

import (
	"embed"
	"io/fs"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/i18n"
	_ "github.com/egoist/mygo/locales/zh-Hans"
)

//go:embed locales/*.json
var files embed.FS

var (
	messages  *i18n.Catalog
	languages []string
	current   atomic.Pointer[language]
)

type language struct {
	tag    string
	labels []string
	counts sync.Map // countKey -> string, discarded on a language change
}

type countKey struct {
	key string
	n   int
}

func init() {
	dir, err := fs.Sub(files, "locales")
	if err != nil {
		panic(err)
	}
	messages, err = i18n.NewCatalog(dir, "en")
	if err != nil {
		panic(err)
	}
	languages = messages.Languages()
	i18n.Register(messages)
	Set(messages.Source())
}

// Set runs at startup and on system language changes.
func Set(tag string) {
	tag = i18n.Match([]string{tag}, languages)
	if tag == "" {
		tag = messages.Source()
	}
	l := &language{tag: tag, labels: []string{tag}}
	switch tag {
	case "en":
		l.labels = append(l.labels, "en-US")
	case "zh-CN":
		l.labels = append(l.labels, "zh-Hans", "zh")
	}
	current.Store(l)
}

// Language returns the matched catalog, which can differ from the OS locale.
func Language() string { return current.Load().tag }

// Key defers translation of a static option until it is shown.
type Key string

func (k Key) Text() string { return T(string(k)) }

func T(key string) string { return messages.Format(current.Load().tag, key, nil) }

func With(key, name string, value any) string {
	return messages.Format(current.Load().tag, key, map[string]any{name: value})
}

// Activity summaries redraw every frame. Only keep small counts for the
// fixed set of plural messages. Never cache host text or unbounded counts.
func Count(key string, n int) string {
	if n < 0 || n > 32 {
		return With(key, "count", n)
	}
	l := current.Load()
	k := countKey{key, n}
	if text, ok := l.counts.Load(k); ok {
		return text.(string)
	}
	text := messages.Format(l.tag, key, map[string]any{"count": n})
	l.counts.Store(k, text)
	return text
}

// Label selects a host-provided translation when rendering. The same
// observation can be used in different languages without changing its IDs.
func Label(display map[string]any) string {
	labels, _ := display["locales"].(map[string]any)
	for _, tag := range current.Load().labels {
		if name, _ := labels[tag].(string); name != "" {
			return name
		}
	}
	fallback, _ := display["label"].(string)
	return fallback
}

// Matches recognizes a demo greeting in any supported language.
func Matches(key, text string) bool {
	for _, tag := range languages {
		if messages.Format(tag, key, nil) == text {
			return true
		}
	}
	return false
}
