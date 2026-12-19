package desktop

import (
	"embed"

	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

const PageID native.Page = "page:databases"
const preferenceKey = string(PageID) + "/database-workspace"

//go:embed locales/*.yml
var workspaceLocales embed.FS

func Register(assembly *native.Assembly) {
	assembly.WorkspacePages = append(assembly.WorkspacePages, Page())
	assembly.Locales = append(assembly.Locales, workspaceLocales)
	assembly.RegisterComposerReference(native.ComposerReferenceDatabases)
	registerLinks(assembly)
}

func Page() native.NativePage {
	return native.NativePage{
		Page:       PageID,
		Feature:    native.Feature{ID: string(PageID), Icon: icons.Database, Label: "code_databases", DefaultPinned: true, LegacyPackage: "databases"},
		BindWindow: bindWindow,
	}
}

func bindWindow(binding native.WindowContext) native.WindowBinding {
	services, ok := view.WindowServices(binding.Context)
	if !ok || services.Prepare == nil || services.Execute == nil || services.Post == nil {
		return native.WindowBinding{}
	}
	w := newWorkspace(binding.Context, binding.Visible, services)
	w.app = binding.App
	w.start()
	return native.WindowBinding{
		Render: w.render,
		Slots:  w.slots,
		Sync:   w.sync,
		Close:  w.close,
	}
}
