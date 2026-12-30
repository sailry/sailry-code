package mobile

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/term"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func tabs() []string {
	return []string{i18n.T("home_messages"), i18n.T("directory_assistants"), i18n.T("common_projects"), i18n.T("home_me")}
}

func (a *app) pending() bool {
	return slices.ContainsFunc(a.overview.Chats, func(ch inbox.Chat) bool { return ch.Pending })
}

// Let the final row clear the floating navigation when scrolled to the end.
const dockClearance = 96

func (a *app) newConversation() {
	a.recipient, a.page = "", composeChat
}

func (a *app) homePlaceholder() bool {
	if a.tab == 3 {
		return a.alerts.denied
	}
	switch a.tab {
	case 1:
		return len(a.overview.Bots) == 0
	case 2:
		return len(a.overview.Projects) == 0
	}
	return false
}

var bellOff = glyph("<path d='M2 2l20 20M8 5a6 6 0 0 1 10 4v4M6 8v4c0 3-2 4-2 5h13M10 20a2 2 0 0 0 4 0'/>")

const (
	shortcutHeight = 94
	filterHeight   = 52
	chatRowHeight  = 80
)

var newAssistant = glyph("<circle cx='9' cy='8' r='4'/><path d='M2 21a7 7 0 0 1 11-6m5-2v8m-4-4h8'/>")
var newTeam = glyph("<circle cx='9' cy='8' r='4'/><path d='M2 21a7 7 0 0 1 14 0m0-17a4 4 0 0 1 0 8m1 2q5 1 5 7'/>")

func age(t time.Time) string {
	return conversationDate(t, time.Now())
}

// Calendar boundaries avoid a 24-hour window spanning two local dates.
func conversationDate(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.In(now.Location())
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !local.Before(today) && local.Before(today.AddDate(0, 0, 1)):
		return local.Format("15:04")
	case local.Before(today) && !local.Before(today.AddDate(0, 0, -1)):
		return i18n.T("common_yesterday")
	case local.Before(today) && !local.Before(today.AddDate(0, 0, -6)):
		week := [...]string{i18n.T("home_sun"), i18n.T("home_mon"), i18n.T("home_tue"), i18n.T("home_wed"), i18n.T("home_thu"), i18n.T("home_fri"), i18n.T("home_sat")}
		return week[local.Weekday()]
	default:
		return local.Format("01/02")
	}
}

// Filter indices into the current snapshot. Only visible rows need a chat copy.
type chatRows struct {
	chats []inbox.Chat
	index []int
}

func (rows chatRows) at(i int) inbox.Chat {
	if rows.index != nil {
		i = rows.index[i]
	}
	return rows.chats[i]
}

func (rows chatRows) count() int {
	if rows.index != nil {
		return len(rows.index)
	}
	return len(rows.chats)
}

func (a *app) filteredChats(filter int, search *viewport.TextSearch) chatRows {
	rows := chatRows{chats: a.overview.Chats}
	if filter == 0 && (search == nil || search.Query() == "") {
		return rows
	}
	rows.index = make([]int, 0, len(rows.chats))
	for i, ch := range rows.chats {
		if filter == 1 && !ch.Unread || filter == 2 && !ch.Group || filter == 3 && !ch.Pending {
			continue
		}
		if search.Matches(i, ch.Title, ch.Preview) {
			rows.index = append(rows.index, i)
		}
	}
	return rows
}

// Limit shaping work to a single line, including when a draft or host
// snapshot contains the full message. Search still sees the original text.
func previewLine(text string) string {
	const limit = 768
	text = strings.TrimSpace(text)
	truncated := len(text) > limit
	if truncated {
		end := limit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	var line strings.Builder
	for word := range strings.FieldsSeq(text) {
		if len(word) == len(text) && !truncated {
			return text
		}
		if line.Len() == 0 {
			line.Grow(len(text) + len("…"))
		} else {
			line.WriteByte(' ')
		}
		line.WriteString(word)
	}
	if truncated {
		line.WriteString("…")
	}
	return line.String()
}

func (a *app) showBot(b inbox.Bot) { a.parent = a.page; a.bot = b; a.page = contact }

func (a *app) currentBot() inbox.Bot {
	for _, current := range a.overview.Bots {
		if current.ID == a.bot.ID {
			return current
		}
	}
	return a.bot
}

func (a *app) openTerminal(id string) {
	p := a.overview.Project(id)
	if p == nil {
		a.notice = i18n.T("home_project_unavailable")
		return
	}
	project := a.projectResources(p)
	project["computer"] = a.hostLabel()
	if a.demo != nil {
		project["sample"] = true
	}
	a.terminal = term.New(a.host, a.client, project, func() {
		if a.win != nil {
			a.win.Invalidate()
		}
	})
	a.page = terminal
}

func deviceName(p wire.Object) string {
	r, _ := p["relationship"].(wire.Object)
	if name := wire.String(r, "name"); name != "" {
		return name
	}
	id := wire.String(p, "id")
	return fmt.Sprintf("%s %s", i18n.T("common_computer"), id[:min(8, len(id))])
}

func (a *app) hostLabel() string {
	if a.demo != nil {
		if name := wire.String(a.sample, "computer"); name != "" {
			return name
		}
		return i18n.T("demo_studio_mac")
	}
	return deviceName(a.address)
}

func themeNames() map[mygo.ThemeSource]string {
	return map[mygo.ThemeSource]string{mygo.ThemeSystem: i18n.T("theme_system"), mygo.ThemeLight: i18n.T("theme_light"), mygo.ThemeDark: i18n.T("theme_dark")}
}

// Each preview paints its own colors, independent of the active mode. The
// system sample splits the same scene so the messages cross the seam.
func (b brandColor) preview(pt *ui.Painter, r ui.Rect, mode mygo.ThemeSource) {
	pt.Clip(r, 14, func() {
		paint := func(t *ui.Theme) {
			fill, _ := viewport.Primary(t)
			card := t.Surface
			if t.Dark {
				card = t.SurfaceHover
				pt.Fill(r, t.Background, 0)
			} else {
				pt.FillGradient(r, ui.LinearGradient{Angle: 145, From: sky.Mix(b.day.Accent, .045), To: t.Background}, 0)
			}
			pt.Fill(ui.Rect{X: r.X + .34*r.W, Y: r.Y + 8, W: .32 * r.W, H: 6}, b.night.SurfaceHover, 3)
			pt.Fill(ui.Rect{X: r.X + .30*r.W, Y: r.Y + 21, W: .62 * r.W, H: 18}, fill, 8)
			for i, h := range []float32{26, 16} {
				pt.Fill(ui.Rect{X: r.X + .08*r.W, Y: r.Y + 47 + float32(i)*34, W: .72 * r.W, H: h}, card, 7)
			}
			pt.Fill(ui.Rect{X: r.X + .08*r.W, Y: r.Y + r.H - 26, W: .84 * r.W, H: 18}, card, 9)
		}
		switch mode {
		case mygo.ThemeDark:
			paint(b.night)
		case mygo.ThemeLight:
			paint(b.day)
		default:
			paint(b.day)
			right := r
			right.W *= .5
			right.X += right.W
			pt.Clip(right, 0, func() { paint(b.night) })
		}
	})
}

func (a *app) selectTab(tab int) {
	a.tab, a.searching, a.alerts.denied = tab, false, false
	a.query, a.notice = "", ""
}

func (a *app) retryConnection() {
	// The controller may have learned a relay since this snapshot. Offer a
	// hint, not a diagnosis, without waiting for another directory read.
	if wire.LocalOnly(a.address) {
		a.alerts.toast = i18n.T("home_local_only")
	}
	a.beginRecovery()
	a.reconnect()
}

func (a *app) chatPreview(ch inbox.Chat) (inbox.Chat, string) {
	var delivery string
	if pending := a.outbox.Messages(ch.ID); len(pending) > 0 {
		for i := len(pending) - 1; i >= 0; i-- {
			if pending[i].State != inbox.Sent {
				delivery = deliveryLabel(pending[i].State)
				ch.Preview = pending[i].Text
				break
			}
		}
	}
	if ch.Title == "" {
		ch.Title = i18n.T("chat_conversation")
	}
	return ch, delivery
}

func (a *app) contactIndices(group bool) []int {
	var result []int
	for i, bot := range a.overview.Bots {
		if bot.Group == group {
			result = append(result, i)
		}
	}
	return result
}

func (a *app) contactDescription(b inbox.Bot) string {
	description := wire.String(b.Profile, "description")
	if b.Group {
		members := a.overview.Members(inbox.Chat{BotID: b.ID, Group: true})
		names := make([]string, 0, len(members))
		for _, member := range members {
			names = append(names, member.Name)
		}
		if len(names) > 0 {
			description = strings.Join(names, i18n.T("common_list_separator"))
		}
	}
	return description
}

func (a *app) projectChats() (map[string]int, []int) {
	chats := a.overview.Chats
	latest := make(map[string]int)
	var recent []int
	for i := range chats {
		id := chats[i].ProjectID
		if id == "" {
			continue
		}
		if old, ok := latest[id]; !ok || chats[i].Updated.After(chats[old].Updated) {
			latest[id] = i
		}
		if len(recent) < 5 {
			recent = append(recent, i)
		}
	}
	return latest, recent
}

func (a *app) projectInfo(p wire.Object, latest map[string]int) (inbox.Chat, string, bool) {
	id := wire.String(p, "id")
	chats := a.overview.Chats
	var ch inbox.Chat
	if index, ok := latest[id]; ok {
		ch = chats[index]
	}
	summary := ""
	for _, tree := range a.overview.Worktrees {
		if tree["id"] == p["worktree"] && tree["project"] == id {
			summary = wire.String(tree, "branch")
			break
		}
	}
	if a.demo != nil {
		summary = "main"
		if id == "lumen" {
			summary = "fix/login"
		}
	}
	isBranch := summary != ""
	if !isBranch {
		summary = previewLine(ch.Preview)
	}
	return ch, summary, isBranch
}

func (a *app) chooseMode(mode mygo.ThemeSource) {
	a.mode = mode
	if a.win != nil {
		mygo.Theme.SetSource(mode)
		if preferences.Set("appearance", mode) != nil {
			a.notice = i18n.T("theme_save_failed")
		}
	}
}

func (a *app) chooseBrand(b brandColor) {
	if a.win != nil && preferences.Set("brandColor", b.key) != nil {
		a.notice = i18n.T("theme_save_failed")
		return
	}
	a.brand = b.key
	a.notice = ""
}
