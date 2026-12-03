package desktop

import (
	"context"
	"sync"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

const PageID native.Page = "page:ssh"

// preferenceKey keeps this page's column widths and folds apart from any
// package workspace, including a third-party package that is named ssh.
const preferenceKey = string(PageID) + "/ssh-workspace"

func Register(assembly *native.Assembly) {
	assembly.WorkspacePages = append(assembly.WorkspacePages, Page())
	assembly.Locales = append(assembly.Locales, Locales)
	assembly.RegisterComposerReference(native.ComposerReferenceSSH)
	registerLinks(assembly)
}

func Page() native.NativePage {
	return native.NativePage{
		Page: PageID,
		// The page takes over the navigation of the retired official ssh package.
		Feature:    native.Feature{ID: string(PageID), Icon: icons.Command, Label: "ssh", DefaultPinned: true, LegacyPackage: "ssh"},
		BindWindow: bindWindow,
	}
}

// window is the SSH page in one live window. The page state exists while the
// page is shown; transfers and sidebar folder state belong to the window and
// persist across hiding and reopening.
type window struct {
	ctx       context.Context
	visible   func() bool
	services  view.Services
	transfers *transferStore
	sidebar   *sshSidebar

	mu   sync.Mutex
	page *sshPage
}

func bindWindow(binding native.WindowContext) native.WindowBinding {
	services, ok := view.WindowServices(binding.Context)
	if !ok || services.Prepare == nil || services.Execute == nil || services.Post == nil {
		return native.WindowBinding{}
	}
	p := &window{
		ctx:       binding.Context,
		visible:   binding.Visible,
		services:  services,
		transfers: newTransferStore(),
		sidebar:   newSSHSidebar(),
	}
	return native.WindowBinding{Render: p.render, Slots: p.slots, Sync: p.sync, Close: p.close}
}

func (p *window) current() *sshPage {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || !p.visible() {
		return nil
	}
	if p.page == nil {
		p.page = newSSHPage(p.ctx, p.services, p.transfers, p.sidebar)
	}
	return p.page
}

func (p *window) render(c *ui.Context) {
	page := p.current()
	if page == nil {
		unavailable(c)
		return
	}
	page.render(c)
}

func (p *window) slots() native.WorkspaceSlots {
	page := p.current()
	if page == nil {
		return native.WorkspaceSlots{
			PreferenceKey:      preferenceKey,
			MinNavigationWidth: 220,
			MinDetailsWidth:    320,
			DetailsLabel:       "ssh_assistant",
			Navigation: func(c *ui.Context) {
				p.sidebar.render(c, nil, nil, [16]byte{}, true, sshSidebarCallbacks{})
			},
		}
	}
	return page.slots()
}

// sync releases the page and its mounted views when the page is no longer shown.
func (p *window) sync() {
	if p.visible() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.release()
}

func (p *window) close() {
	p.mu.Lock()
	p.release()
	p.mu.Unlock()
	p.transfers.close()
}

func (p *window) release() {
	if p.page != nil {
		p.page.close()
		p.page = nil
	}
}

func unavailable(c *ui.Context) {
	kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}).Grow(1).Justify(ui.Center)
}
