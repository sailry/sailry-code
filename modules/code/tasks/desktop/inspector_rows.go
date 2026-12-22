package desktop

import (
	"cmp"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The section owns its length and disclosure. Read its ordered snapshot once
// per board publication, and compare only mounted rows, including rows first
// opened after the last publication.
func inspectorRows[T any, K comparable](c *ui.Context, b *boardView, observeHost func(), count int, read func() []T, key func(int, T) K, draw func(T, K)) {
	p := b.observe(c)
	var rows []T
	var revision uint64
	type entry struct {
		item  T
		key   K
		valid bool
	}
	kit.InspectorList(c, count, 2, func(c *ui.Context, i int) {
		row := ui.NewMemoFunc(func() entry {
			if next := p.data.read(); rows == nil || next != revision {
				rows, revision = read(), next
			}
			if i >= len(rows) {
				return entry{}
			}
			// Session activity and project names can change independently
			// of the task board. Only their projected values reach the row.
			if observeHost != nil {
				observeHost()
			}
			return entry{rows[i], key(i, rows[i]), true}
		}, func(a, b entry) bool { return a.valid == b.valid && a.key == b.key })
		ui.Dynamic(func() {
			if v := row.Get(); v.valid {
				draw(v.item, v.key)
			}
		})
	})
}

// Keep the task action's expected revision and destination with its visible
// status. A delivery check can change with the charter alone.
type inspectorTask struct {
	id, revision                               uint64
	title, status, action, branch, commit      string
	node, execution                            protocol.NodeID
	project                                    protocol.ProjectID
	session                                    protocol.SessionID
	review, needsAction, check, busy, finished bool
	tone                                       style.Color
}

func (b *boardView) inspectorTask(c *ui.Context, item service.Item, waiting bool) inspectorTask {
	label, tone, _ := taskStatus(c, b, item)
	if waiting && !item.NeedsOwnerAction() {
		tone, label = theme.Of(c).Warning, i18n.T(c, "tasks_waiting")
	}
	return inspectorTask{
		id: item.ID, revision: item.Revision, title: item.Title, status: label, tone: tone,
		node: item.Node, execution: item.ExecutionNode, project: item.Project, session: item.Assignment,
		action: item.RequestedReviewAction(), review: item.NeedsOwnerReview(), needsAction: item.NeedsOwnerAction(),
		check: b.needsDeliveryCheck(item), branch: item.Branch, commit: item.ReviewCommit,
		finished: item.Finished(), busy: !item.Finished() && b.itemIsBusy(item),
	}
}

type inspectorSource struct {
	id, name, projectName, target, problem string
	project                                protocol.ProjectID
	kind                                   service.SourceKind
	enabled                                bool
}

func (b *boardView) inspectorSource(_ int, src service.ProjectSource) inspectorSource {
	return inspectorSource{src.ID, src.Name, b.projectName(src.Project), engineeringSourceTarget(src),
		src.Cursor.LastError, src.Project, src.Kind, src.Enabled}
}

type inspectorIssue struct {
	id                  uint64
	title, caption, age string
}

func (b *boardView) inspectorIssue(c *ui.Context, item service.TriageItem) inspectorIssue {
	caption := cmp.Or(b.issueCaption(item), item.Author, item.Ref.Provider)
	age := ""
	if item.UpdatedAt > 0 {
		age = i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())
	}
	return inspectorIssue{item.ID, item.Title, caption, age}
}
