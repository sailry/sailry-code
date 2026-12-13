package form

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestModelSearchAcrossChannels(t *testing.T) {
	var models []inbox.ModelOption
	for i := range 1000 {
		provider := wire.Object{"id": "channel", "name": "Alpha"}
		if i >= 998 {
			provider = wire.Object{"id": "provider-other", "name": "Beta"}
		}
		models = append(models, inbox.ModelOption{Provider: provider, Model: wire.Object{"id": fmt.Sprintf("m-%03d", i), "display_name": fmt.Sprintf("Friendly %03d", i)}})
	}
	v := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ModelList(c, models, func(c *ui.Context) { ui.Text(c, "Use default").Height(58) }, func(c *ui.Context, m inbox.ModelOption) {
				ui.Text(c, wire.String(m.Model, "id")).Height(58)
			})
		})
	}, 320, 440)
	tap := func(name string) {
		t.Helper()
		if err := v.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	tap("Search models")
	v.Type("BeTa")
	if !v.HasText("m-999") || v.HasText("Use default") || v.HasText("Alpha") {
		t.Error("provider name did not filter")
	}
	tap("Clear search")
	if !v.HasText("Use default") {
		t.Error("default did not return on clear")
	}
	for _, q := range []string{"provider-other", "FRIENDLY 999", "M-999"} {
		v.Type(q)
		if !v.HasText("m-999") || v.HasText("m-000") {
			t.Fatalf("query or input focus lost for %q", q)
		}
		tap("Clear search")
	}
	v.Type("missing")
	if !v.HasText("No matching models") {
		t.Error("missing empty state")
	}
}
