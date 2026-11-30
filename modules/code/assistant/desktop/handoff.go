package desktop

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type handoffDraft struct {
	node                  protocol.NodeID
	project               protocol.ProjectID
	session               protocol.SessionID
	intro, text           string
	userLabel, replyLabel string
	reading               bool
}

func (p *workbench) sessionMenuEntry(c *ui.Context, target native.SessionMenuTarget) native.SessionMenuEntry {
	base := p.hosts.base
	project, err := protocol.ParseProjectID(target.Project)
	var session protocol.SessionID
	if err != nil || session.UnmarshalText([]byte(target.Session)) != nil || base.Snapshot == nil {
		return native.SessionMenuEntry{}
	}
	node := base.Node
	if target.Node != "" {
		value, err := hex.DecodeString(target.Node)
		if err != nil || len(value) != len(node) {
			return native.SessionMenuEntry{}
		}
		copy(node[:], value)
	}
	snap, ok := base.Snapshot(node)
	if !ok || snap == nil || !slices.ContainsFunc(snap.Sessions, func(s view.Session) bool {
		return s.ID == session && s.Project != nil && *s.Project == project && !s.Archived &&
			s.Association == nil && s.ProjectTask == nil && s.Delegation == nil && s.Config.Resource == nil && s.Config.Assistant == nil
	}) {
		return native.SessionMenuEntry{}
	}
	d := &handoffDraft{node: node, project: project, session: session,
		userLabel: i18n.T(c, "assistant_handoff_user"), replyLabel: i18n.T(c, "assistant_handoff_reply"), intro: i18n.T(c, "assistant_handoff_draft",
			"project", target.ProjectName, "project_id", project.String(), "title", target.Title, "session", session.String())}
	return native.SessionMenuEntry{Label: i18n.T(c, "assistant_handoff"), Run: func() {
		p.switchHost(node, func() {
			p.boardItem = 0
			if !slices.ContainsFunc(p.handoffs, func(pending *handoffDraft) bool { return pending.node == node && pending.session == session }) {
				p.handoffs = append(p.handoffs, d)
			}
			p.selectRecipient(sailry)
		})
	}}
}

// Stage an editable request in Sailry. Sending it is the user's confirmation.
func (p *workbench) stageHandoff() {
	if !p.active || !p.loaded || p.view != viewRecipient || len(p.handoffs) == 0 {
		return
	}
	next := slices.IndexFunc(p.handoffs, func(d *handoffDraft) bool { return d.node == p.services.Node })
	if next < 0 {
		return
	}
	d := p.handoffs[next]
	if d.reading {
		return
	}
	mount := p.projection.Conversation
	if mount.AppendPrompt == nil || p.projection.ReadOnly {
		return
	}
	if d.text != "" {
		if mount.AppendPrompt(d.text) {
			p.handoffs = slices.Delete(p.handoffs, next, next+1)
			p.invalidate()
		}
		return
	}
	s, ok := p.data.sessions[d.session]
	if !ok || s.Project == nil || *s.Project != d.project {
		p.handoffs = slices.Delete(p.handoffs, next, next+1)
		p.setErr(errors.New("source conversation is unavailable"))
		p.invalidate()
		return
	}
	ctx, services := p.readContext, p.services
	if ctx == nil || services.Async == nil || services.Post == nil || services.Prepare == nil || services.Execute == nil {
		return
	}
	d.reading = true
	if !services.Async(func() {
		text, err := handoffSummary(ctx, services, d)
		services.Post(func(*ui.Context) {
			d.reading = false
			if p.closed {
				return
			}
			if ctx.Err() == nil {
				if err != nil {
					if i := slices.Index(p.handoffs, d); i >= 0 {
						p.handoffs = slices.Delete(p.handoffs, i, i+1)
					}
					p.setErr(err)
				} else {
					d.text = strings.TrimSpace(d.intro + "\n\n" + text)
				}
			}
			p.invalidate()
		})
	}) {
		d.reading = false
	}
}

func handoffSummary(ctx context.Context, services view.Services, draft *handoffDraft) (string, error) {
	session := draft.session
	out, err := services.Execute(ctx, services.Prepare(protocol.Command{Kind: "read_conversation", Data: &protocol.CommandReadConversationPayload{Session: session, Limit: 8}}))
	if err != nil {
		return "", err
	}
	var page *protocol.ConversationHistory
	switch v := out.Data.(type) {
	case protocol.ConversationHistory:
		page = &v
	case *protocol.ConversationHistory:
		page = v
	}
	if page == nil || page.Page.Session != session {
		return "", errors.New("unexpected source conversation response")
	}
	// Keep the latest user request and reply. Hidden reasoning, tools and
	// attachments are never copied into another conversation.
	var excerpts []string
	seen := map[string]bool{}
	for _, entry := range slices.Backward(page.Page.Entries) {
		if entry.Author != "user" && entry.Author != "assistant" || seen[entry.Author] {
			continue
		}
		var parts []string
		for _, part := range entry.Parts {
			if part.Kind != "text" {
				continue
			}
			switch v := part.Data.(type) {
			case *string:
				if v != nil {
					parts = append(parts, *v)
				}
			case string:
				parts = append(parts, v)
			}
		}
		text := []rune(strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
		if len(text) == 0 {
			continue
		}
		if len(text) > 1000 {
			text = append(text[:999], '…')
		}
		label := draft.userLabel
		if entry.Author == "assistant" {
			label = draft.replyLabel
		}
		excerpts = append(excerpts, label+"\n"+string(text))
		seen[entry.Author] = true
		if len(seen) == 2 {
			break
		}
	}
	slices.Reverse(excerpts)
	return strings.Join(excerpts, "\n\n"), nil
}
