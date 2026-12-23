package mobile

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-code/internal/mobile/attention"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/settings"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Demo state lives only in memory. It has no client, stored commands or PTY.
func (a *app) startDemo() {
	previous := a.address
	if a.demo != nil {
		previous = a.demoReturn
	}
	a.reset()
	a.demoReturn = previous
	a.host, a.disconnect = context.WithCancel(context.Background())
	a.page = home
	a.savedLong, a.long = a.long, false
	a.demo = map[string][]inbox.Message{}
	a.sample = wire.Object{"current": "studio", "devices": []wire.Object{
		{"id": "studio", "relationship": wire.Object{"name": i18n.T("demo_studio_mac")}},
		{"id": "notebook", "relationship": wire.Object{"name": "MacBook Pro"}},
		{"id": "build", "entry_address": wire.Object{"id": "studio"}, "relationship": wire.Object{"name": i18n.T("demo_build_server")}},
	}}
	channel := settings.SampleChannel()
	a.overview = inbox.Overview{
		Defaults:  wire.Object{"provider": channel["id"], "model": channel["default_model"], "mode": "code", "permission": "ask", "effort": "medium", "options": wire.Object{}},
		Providers: []wire.Object{channel},
		Bots: []inbox.Bot{
			{ID: "team:dev", Name: i18n.T("demo_dev_team"), Group: true, Members: []string{"role:b", "role:c", "role:d"}},
			{ID: "role:b", Name: i18n.T("demo_chen")},
			{ID: "role:c", Name: i18n.T("demo_tang")},
			{ID: "role:d", Name: i18n.T("demo_zhou")},
			{ID: "role:e", Name: i18n.T("demo_qian")},
			{ID: "team:design", Name: i18n.T("demo_design_team"), Group: true, Members: []string{"role:c", "role:e"}},
		},
		Projects: []wire.Object{{"id": "atlas", "name": i18n.T("demo_harbor_api")}, {"id": "lumen", "name": "Lumen Web"}, {"id": "mobile", "name": i18n.T("demo_mobile_design")}, {"id": "go", "name": "sailry-go"}},
	}
	for i := range a.overview.Bots {
		b := &a.overview.Bots[i]
		var description string
		switch b.ID {
		case "team:dev":
			description = i18n.T("demo_dev_description")
		case "team:design":
			description = i18n.T("demo_design_description")
		case "role:b":
			description = i18n.T("demo_frontend_description")
		case "role:c":
			description = i18n.T("demo_design_role_description")
		case "role:d":
			description = i18n.T("demo_test_description")
		case "role:e":
			description = i18n.T("demo_research_description")
		default:
			continue
		}
		b.Profile = wire.Object{"id": strings.TrimPrefix(b.ID, "role:"), "name": b.Name, "revision": 1, "description": description}
		switch b.ID {
		case "team:dev":
			b.Profile["instructions"] = i18n.T("demo_dev_instructions")
		case "role:b":
			b.Profile["instructions"] = i18n.T("demo_frontend_instructions")
		}
		if b.Group {
			b.Profile["id"] = strings.TrimPrefix(b.ID, "team:")
			var ids []string
			for _, id := range b.Members {
				ids = append(ids, strings.TrimPrefix(id, "role:"))
			}
			b.Profile["members"], b.Profile["lead"] = ids, ids[0]
		} else if icon := map[string]string{"role:b": "bot-drop-pink", "role:c": "bot-star-yellow", "role:d": "bot-square-blue", "role:e": "bot-flower-green"}[b.ID]; icon != "" {
			b.Profile["appearance"] = wire.Object{"icon": icon}
		}
		a.sample[b.ID] = b.Profile
	}
	now := time.Now()
	for i, row := range []struct {
		owner             string
		question, preview string
	}{
		{"team:dev", i18n.T("demo_compare_home"), i18n.T("demo_theme_preview")},
		{"role:b", i18n.T("demo_sign_in_small_phone"), i18n.T("demo_sign_in_focus")},
		{"atlas", i18n.T("demo_rate_limit_question"), i18n.T("demo_rate_limit_reply")},
		{"role:c", i18n.T("demo_mobile_sign_in"), i18n.T("demo_sign_in_reply")},
		{"role:d", i18n.T("demo_friday_checks"), i18n.T("demo_friday_reply")},
		{"team:design", i18n.T("demo_review_screens"), i18n.T("demo_review_reply")},
		{"role:e", i18n.T("demo_interview_question"), i18n.T("demo_interview_reply")},
		{"lumen", i18n.T("demo_keep_filters"), i18n.T("demo_filters_reply")},
		{"mobile", i18n.T("demo_navigation_question"), i18n.T("demo_navigation_reply")},
		{"go", i18n.T("demo_reconnect_question"), i18n.T("demo_reconnect_reply")},
		{"team:dev", i18n.T("demo_release_checklist"), i18n.T("demo_install_reply")},
		{"role:b", i18n.T("demo_review_dark_theme"), i18n.T("demo_contrast_reply")},
		{"atlas", i18n.T("demo_review_redirect"), i18n.T("demo_redirect_reply")},
		{"team:dev", i18n.T("demo_chat_review"), i18n.T("demo_chat_reply")},
		{"role:b", i18n.T("demo_pin_filters"), i18n.T("demo_rounded_list_reply")},
		{"atlas", i18n.T("demo_deployment_checks"), i18n.T("demo_config_reply")},
	} {
		id := fmt.Sprint(i)
		ch := inbox.Chat{ID: id, Preview: row.preview, Updated: now.Add(-time.Duration(i*i) * 8 * time.Minute), Unread: i == 0 || i == 3, Running: i == 1, Pending: i == 0}
		if p := a.overview.Project(row.owner); p != nil {
			ch.ProjectID, ch.Title = row.owner, wire.String(p, "name")
		} else {
			for _, b := range a.overview.Bots {
				if b.ID == row.owner {
					ch.BotID, ch.Title, ch.Group = b.ID, b.Name, b.Group
					break
				}
			}
		}
		if i >= 10 {
			ch.Title = row.question
			ch.Updated = now.AddDate(0, 0, -1-2*((i-10)/3)).Add(-time.Duration((i-10)%3) * time.Minute)
		}
		if ch.BotID != "" && slices.ContainsFunc(a.overview.Chats, func(current inbox.Chat) bool { return current.BotID == ch.BotID }) {
			ch.ReadOnly, ch.BotHistory = ch.Group, !ch.Group
			a.overview.Archived = append(a.overview.Archived, ch)
		} else {
			a.overview.Chats = append(a.overview.Chats, ch)
		}
		m := inbox.Message{ID: "answer", Text: row.preview}
		if ch.Group {
			if name, text, ok := strings.Cut(row.preview, i18n.T("demo_author_separator")); ok {
				m.Author, m.Text = name, text
			}
		}
		q := inbox.Message{ID: "question", Turn: id, User: true, Text: row.question}
		m.Turn = id
		switch i {
		case 0:
			m.Text = attention.SampleQuestion(a.sample, id).Prompt
			a.demo[id] = []inbox.Message{q,
				{ID: "review", Turn: id, Author: i18n.T("demo_zhou"), Text: i18n.T("demo_phone_check")},
				{ID: "coverage", Turn: id, Author: i18n.T("demo_zhou"), Text: i18n.T("demo_keyboard_check")},
				{ID: "layout", Turn: id, Author: i18n.T("demo_tang"), Text: i18n.T("demo_spacing_check")}, m}
		case 1:
			first := inbox.Message{ID: "check", Turn: id, Text: i18n.T("demo_check_widths"),
				Activity: []inbox.Activity{{Kind: "read", Count: 2}, {Kind: "command", Count: 1}}}
			m.Running = true
			m.Steps = []inbox.Step{
				{Description: i18n.T("demo_check_login_page"), State: "completed"},
				{Description: i18n.T("demo_reproduce_focus_issue"), State: "completed"},
				{Description: i18n.T("demo_verify_keyboard_input"), State: "in_progress"},
			}
			m.Completed = 2
			a.demo[id] = []inbox.Message{q, first, m}
		default:
			a.demo[id] = []inbox.Message{q, m}
		}
	}
	a.sampleArchive()
}

func (a *app) simulate(ch inbox.Chat, text, turn string) {
	th := a.thread
	if turn != "" {
		th.stopSampleTurn(turn)
		for i, item := range a.overview.Chats {
			if item.ID == ch.ID {
				a.overview.Chats[i].Running = th.active() != ""
				break
			}
		}
		return
	}
	if ch.BotID != "" && (ch.ID == "" || ch.BotHistory) {
		for i, old := range a.overview.Chats {
			if old.BotID != ch.BotID || old.ProjectID != "" {
				continue
			}
			if old.Running || old.Pending {
				th.issue = i18n.T("chat_finish_current")
				return
			}
			old.ReadOnly, old.BotHistory = old.Group, !old.Group
			a.overview.Archived = append([]inbox.Chat{old}, a.overview.Archived...)
			a.overview.Chats = slices.Delete(a.overview.Chats, i, i+1)
			break
		}
		if ch.BotHistory {
			a.overview.Archived = slices.DeleteFunc(a.overview.Archived, func(old inbox.Chat) bool { return old.ID == ch.ID })
			ch.BotHistory = false
			th.chat = ch
		}
	}
	if ch.ID == "" {
		delete(a.drafts, draftKey(ch))
		ch.ID = fmt.Sprintf("draft-%d", len(a.demo))
		a.drafts[draftKey(ch)] = th.composer
		th.chat = ch
	}
	// Withdrawing a queued message must not allow a later one to reuse its ID.
	id := fmt.Sprintf("input-%d", time.Now().UnixNano())
	input := inbox.Message{ID: id, Turn: id, User: true, Text: text, Files: th.files}
	if q := th.quote; q != nil && q.image != nil {
		input.Files = append(input.Files, *q.image)
	}
	if th.active() != "" || len(th.items) > 0 && th.items[len(th.items)-1].Queued {
		input.Queued, input.QueueItem = true, wire.Object{"revision": 1}
		th.items = append(th.items, input)
	} else {
		th.sampleReply(ch, input)
	}
	th.draft, th.mentions, th.files, th.menu, th.quote = "", nil, nil, "", nil
	a.saveSampleChat(ch)
}

func (th *thread) stopSampleTurn(turn string) {
	for i, item := range th.items {
		if item.Turn == turn && item.Running {
			th.items[i].Running = false
			th.stopped = turn
		}
	}
}

// Deliver the chosen input before any other queued messages, preserving
// their order and the unsent draft in the composer.
func (th *thread) sampleReply(ch inbox.Chat, input inbox.Message) {
	input.Queued, input.QueueItem = false, nil
	reply := suggestedReply(ch, input.Text, len(th.items))
	if len(input.Files) > 0 && input.Text == "" {
		reply = i18n.T("demo_follow_up")
	}
	i := len(th.items)
	for i > 0 && th.items[i-1].Queued {
		i--
	}
	th.items = slices.Insert(th.items, i, input, inbox.Message{ID: input.ID + "r", Turn: input.Turn, Text: reply})
}

func (a *app) sampleQueue(kind string, i int) {
	th, ch := a.thread, a.currentChat()
	input := th.items[i]
	th.items = slices.Delete(th.items, i, i+1)
	switch kind {
	case "send_queued_turn":
		th.stopSampleTurn(th.active())
		ch.Running = false
		th.sampleReply(ch, input)
	case "guide_queued_turn":
		th.sampleReply(ch, input)
	}
	a.saveSampleChat(ch)
}

func (a *app) saveSampleChat(ch inbox.Chat) {
	th := a.thread
	th.scroll.ScrollToEnd()
	a.demo[ch.ID] = th.items
	// Only explicit answers to requests can clear the pending marker.
	ch.Running, ch.Updated = th.active() != "", time.Now()
	ch.Preview = ""
	if len(th.items) > 0 {
		last := th.items[len(th.items)-1]
		ch.Preview = last.Text
		if ch.Preview == "" && len(last.Files) > 0 {
			ch.Preview = attachmentName(last.Files[0])
		}
	}
	a.overview.Chats = append([]inbox.Chat{ch}, slices.DeleteFunc(a.overview.Chats, func(v inbox.Chat) bool { return v.ID == ch.ID })...)
}

// Local replies ask a follow-up without claiming that a command ran.
func suggestedReply(ch inbox.Chat, text string, messages int) string {
	text = strings.ToLower(strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Sentence_Terminal, r)
	}))
	switch {
	case i18n.Matches("demo_hello", text), i18n.Matches("demo_hi", text):
		return i18n.T("demo_greeting_reply")
	case i18n.Matches("demo_thanks", text), text == "thank you":
		return i18n.T("demo_thanks_reply")
	}
	switch {
	case ch.Pending:
		return i18n.T("demo_suggest_theme")
	case ch.Running:
		return i18n.T("demo_suggest_keyboard")
	case messages > 0 && messages%4 == 0:
		return i18n.T("demo_suggest_preserve")
	case ch.ProjectID != "":
		return i18n.T("demo_suggest_review")
	case ch.Group:
		return i18n.T("demo_suggest_team_plan")
	case ch.BotID == "role:c":
		return i18n.T("demo_suggest_compare")
	default:
		return i18n.T("demo_suggest_outcome")
	}
}

// Keep directory changes isolated from the connected host. Deleted contacts
// leave their chats in the local archive, as they do on the computer.
func (a *app) demoContact(id, name string, members []string) {
	index := slices.IndexFunc(a.overview.Bots, func(b inbox.Bot) bool { return b.ID == id })
	if name != "" {
		profile, _ := a.sample[id].(wire.Object)
		bot := inbox.Bot{ID: id, Name: name, Group: strings.HasPrefix(id, "team:"), Profile: profile, Members: members}
		if index < 0 {
			a.overview.Bots = append(a.overview.Bots, bot)
			return
		}
		old := a.overview.Bots[index].Name
		a.overview.Bots[index] = bot
		for i, ch := range a.overview.Chats {
			if ch.BotID == id && ch.Title == old {
				a.overview.Chats[i].Title = name
			}
		}
		return
	}
	if index < 0 {
		return
	}
	a.overview.Bots = slices.Delete(a.overview.Bots, index, index+1)
	for i, b := range a.overview.Bots {
		if !b.Group || !slices.Contains(b.Members, id) {
			continue
		}
		keep := slices.DeleteFunc(b.Members, func(member string) bool { return member == id })
		a.overview.Bots[i].Members = keep
		if b.Profile != nil {
			removed := strings.TrimPrefix(id, "role:")
			raw, _ := b.Profile["members"].([]string)
			b.Profile["members"] = slices.DeleteFunc(raw, func(member string) bool { return member == removed })
			if b.Profile["lead"] == removed {
				delete(b.Profile, "lead")
			}
			if overrides, ok := b.Profile["member_models"].(wire.Object); ok {
				delete(overrides, removed)
			}
		}
	}
	for i := range a.overview.Archived {
		if ch := &a.overview.Archived[i]; ch.BotID == id {
			ch.ReadOnly, ch.BotHistory = true, false
		}
	}
	a.overview.Chats = slices.DeleteFunc(a.overview.Chats, func(ch inbox.Chat) bool {
		if ch.BotID != id {
			return false
		}
		ch.ReadOnly, ch.BotHistory = true, false
		a.overview.Archived = append(a.overview.Archived, ch)
		return true
	})
}
