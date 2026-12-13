package inbox

import (
	"iter"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// ModelOption keeps the host's model and its channel together. Model IDs need
// only be unique within a channel.
type ModelOption struct {
	Provider, Model wire.Object
}

func (m ModelOption) Matches(config wire.Object) bool {
	return m.Provider["id"] == config["provider"] && m.Model["id"] == config["model"]
}

// A capability lookup happens on every chat frame. Stop on the first match
// without copying an entire decoded catalog into an intermediate slice.
func providerModels(p wire.Object) iter.Seq[wire.Object] {
	return func(yield func(wire.Object) bool) {
		switch list := p["models"].(type) {
		case []wire.Object:
			for _, m := range list {
				if !yield(m) {
					return
				}
			}
		case []any:
			for _, entry := range list {
				if m, ok := entry.(wire.Object); ok && !yield(m) {
					return
				}
			}
		}
	}
}

func (o Overview) Model(config wire.Object) wire.Object {
	for _, p := range o.Providers {
		if p["id"] != config["provider"] {
			continue
		}
		for m := range providerModels(p) {
			if m["id"] == config["model"] {
				return m
			}
		}
	}
	return nil
}

func EnabledModels(providers []wire.Object) []ModelOption {
	models := []ModelOption{}
	for _, p := range providers {
		if p["enabled"] != true || wire.String(p, "id") == "" {
			continue
		}
		for m := range providerModels(p) {
			if wire.String(m, "id") != "" && m["enabled"] != false {
				models = append(models, ModelOption{p, m})
			}
		}
	}
	return models
}
