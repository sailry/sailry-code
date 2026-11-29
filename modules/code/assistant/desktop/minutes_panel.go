package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type minutesUIState struct {
	pageLifetime   uint64
	lastHost       protocol.NodeID
	endingSession  protocol.SessionID
	endingAttempt  int
	busyID         uint64
	attempt        int
	initialized    map[uint64]bool
	selectedTodos  map[uint64]map[uint64]bool
	defaultProject map[uint64]string
}

type minutesUIKey struct{}

func minutesUIOf(c *ui.Context) *minutesUIState {
	return ui.Local(c.Root(), minutesUIKey{}, func() minutesUIState {
		return minutesUIState{
			initialized:    make(map[uint64]bool),
			selectedTodos:  make(map[uint64]map[uint64]bool),
			defaultProject: make(map[uint64]string),
		}
	})
}

func (st *minutesUIState) sync(s screen) {
	if st.lastHost != s.Host {
		*st = minutesUIState{
			lastHost:       s.Host,
			pageLifetime:   s.PageLifetime,
			endingAttempt:  st.endingAttempt + 1,
			attempt:        st.attempt + 1,
			initialized:    make(map[uint64]bool),
			selectedTodos:  make(map[uint64]map[uint64]bool),
			defaultProject: make(map[uint64]string),
		}
		return
	}
	if st.pageLifetime != s.PageLifetime {
		st.pageLifetime = s.PageLifetime
		if st.endingSession != (protocol.SessionID{}) {
			st.endingSession = protocol.SessionID{}
			st.endingAttempt++
		}
		if st.busyID != 0 {
			st.busyID = 0
			st.attempt++
		}
	}
}

func (st *minutesUIState) clearEntry(id uint64) {
	delete(st.initialized, id)
	delete(st.selectedTodos, id)
	delete(st.defaultProject, id)
}

func (st *minutesUIState) ensureInitialized(m service.MeetingMinutes) map[uint64]bool {
	if st.initialized == nil {
		st.initialized = make(map[uint64]bool)
	}
	if st.selectedTodos == nil {
		st.selectedTodos = make(map[uint64]map[uint64]bool)
	}
	if st.defaultProject == nil {
		st.defaultProject = make(map[uint64]string)
	}
	if !st.initialized[m.ID] {
		st.initialized[m.ID] = true
		picked := make(map[uint64]bool, len(m.Todos))
		for _, td := range m.Todos {
			picked[td.ID] = true
		}
		st.selectedTodos[m.ID] = picked
	}
	return st.selectedTodos[m.ID]
}

// renderEndMeetingButton renders the group-chat-only "End meeting" header
// action. It is never rendered in project lead, team, or role chats.
func renderEndMeetingButton(c *ui.Context, s screen, a screenActions) {
	if !s.ShowEndMeeting || a.EndMeeting == nil {
		return
	}
	st := minutesUIOf(c)
	st.sync(s)
	tasks := taskUIOf(c)
	busy := st.endingSession != (protocol.SessionID{}) && st.endingSession == s.Session
	disabled := !s.CanEndMeeting || busy
	label := i18n.T(c, "assistant_end_meeting")
	kit.IconButtonHint(c.Key("end-meeting"), iconCircleCheck, label, i18n.T(c, "assistant_end_meeting_hint"), metricsOf(c).control, false).Disabled(disabled).OnClick(func() {
		if disabled {
			return
		}
		sess := s.Session
		groupKey := s.Identity.Key
		st.endingSession = sess
		st.endingAttempt++
		attempt := st.endingAttempt
		a.EndMeeting(sess, groupKey, func(err error) {
			if st.endingAttempt != attempt {
				return
			}
			st.endingSession = protocol.SessionID{}
			if err != nil {
				tasks.finish(c, err, "")
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_end_meeting_queued"))
		})
	})
}

func renderInspectorMinutes(c *ui.Context, s screen, a screenActions) {
	if len(s.SessionMinutes) == 0 {
		return
	}
	st := minutesUIOf(c)
	st.sync(s)
	tasks := taskUIOf(c)

	pendingCount := 0
	for _, entry := range s.SessionMinutes {
		if entry.State == service.MeetingMinutesPending {
			pendingCount++
		} else {
			st.clearEntry(entry.ID)
		}
	}
	inspectorSection(c, "minutes-section", i18n.T(c, "assistant_minutes_heading"), pendingCount, nil, func() {
		for _, entry := range s.SessionMinutes {
			entry := entry
			if entry.State == service.MeetingMinutesPending {
				renderPendingMinutesCard(c, s, a, st, tasks, entry)
			} else {
				renderClosedMinutesCard(c, a, entry)
			}
		}
	})
}

func renderPendingMinutesCard(
	c *ui.Context,
	s screen,
	a screenActions,
	st *minutesUIState,
	tasks *taskBoardUI,
	entry service.MeetingMinutes,
) {
	p, m := theme.Of(c), metricsOf(c)
	picked := st.ensureInitialized(entry)
	busy := st.busyID == entry.ID
	locked := st.busyID != 0 || !s.CanWrite

	var selectedIDs []uint64
	needsDefaultProject := false
	for _, td := range entry.Todos {
		if picked[td.ID] {
			selectedIDs = append(selectedIDs, td.ID)
			if td.Project == (protocol.ProjectID{}) {
				needsDefaultProject = true
			}
		}
	}

	ui.Column(c.Key(fmt.Sprintf("minutes-%d", entry.ID))).FillWidth().Padding(m.cardInset).Gap(m.item).
		Radius(p.RadiusLg).Background(subtleSurfaceFill(p)).Border(1, p.Border).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("title"), entry.Title).FontSize(kit.RowFont).TextColor(p.Foreground).
				SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			kit.Badge(c.Key("state"), i18n.T(c, "assistant_minutes_pending"), kit.Info).Shrink(0)
		})
		ui.Text(c.Key("summary"), entry.Summary).FillWidth().FontSize(kit.RowFont).LineHeight(1.45).TextColor(p.MutedForeground)

		if len(entry.Decisions) > 0 {
			ui.Column(c.Key("decisions")).FillWidth().Gap(kit.TitleGap).Children(func() {
				ui.Text(c.Key("label"), i18n.T(c, "assistant_minutes_decisions")).FontSize(kit.RowFont).TextColor(p.Description()).SingleLine()
				for i, d := range entry.Decisions {
					ui.Row(c.Key(i)).FillWidth().Gap(m.tight).AlignItems(ui.Start).Children(func() {
						ui.Text(c.Key("dot"), "•").FontSize(kit.RowFont).TextColor(p.Description()).Shrink(0)
						ui.Text(c.Key("text"), d).FontSize(kit.RowFont).LineHeight(1.4).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0)
					})
				}
			})
		}

		if len(entry.Todos) > 0 {
			ui.Column(c.Key("todos")).FillWidth().Gap(kit.TitleGap).Children(func() {
				ui.Text(c.Key("label"), i18n.T(c, "assistant_minutes_proposed_todos")).FontSize(kit.RowFont).TextColor(p.Description()).SingleLine()
				for _, td := range entry.Todos {
					td := td
					checked := picked[td.ID]
					var metaTags []string
					if td.Project != (protocol.ProjectID{}) {
						metaTags = append(metaTags, itemProjectName(c, s, td.Project))
					}
					if td.Owner != "" {
						metaTags = append(metaTags, minutesOwnerLabel(c, s, td.Owner))
					}
					ui.Column(c.Key(fmt.Sprintf("todo-%d", td.ID))).FillWidth().MinWidth(0).Gap(kit.TitleGap).Children(func() {
						if locked {
							current := checked
							kit.SwitchRow(c, "toggle", td.Title, td.Description, &current)
						} else if kit.SwitchRow(c, "toggle", td.Title, td.Description, &checked) {
							picked[td.ID] = checked
						}
						if len(metaTags) > 0 {
							kit.Tags(c.Key("meta"), metaTags...).Wrap()
						}
					})
				}
			})
		}

		if needsDefaultProject && len(s.AvailableProjects) > 0 {
			options := make([]kit.SelectOption, 0, len(s.AvailableProjects)+1)
			options = append(options, kit.SelectOption{
				Value: "",
				Label: i18n.T(c, "assistant_no_project"),
			})
			for _, proj := range s.AvailableProjects {
				options = append(options, kit.SelectOption{
					Value: proj.Key,
					Label: proj.Name,
				})
			}
			curProj := st.defaultProject[entry.ID]
			ui.Column(c.Key("default-proj")).FillWidth().Gap(kit.TitleGap).Children(func() {
				ui.Text(c.Key("label"), i18n.T(c, "assistant_minutes_target_project")).FontSize(kit.RowFont).TextColor(p.Description()).SingleLine()
				el, changed := kit.SelectField(c.Key("proj-dd"), fmt.Sprintf("assistant-minutes-proj-%d", entry.ID), &curProj, kit.SelectProps{
					Label:       i18n.T(c, "assistant_project"),
					Placeholder: i18n.T(c, "assistant_no_project"),
					Options:     options,
					Disabled:    locked,
				})
				el.FillWidth()
				if changed {
					st.defaultProject[entry.ID] = curProj
				}
			})
		}

		ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(m.tight).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if a.DismissMinutes != nil {
				kit.Secondary(c.Key("dismiss"), i18n.T(c, "assistant_minutes_dismiss")).Disabled(locked).OnClick(func() {
					st.busyID = entry.ID
					st.attempt++
					attempt := st.attempt
					a.DismissMinutes(entry.ID, func(err error) {
						if st.attempt != attempt {
							return
						}
						st.busyID = 0
						if err != nil {
							tasks.finish(c, err, "")
							return
						}
						st.clearEntry(entry.ID)
						tasks.finish(c, nil, i18n.T(c, "assistant_minutes_dismissed_toast"))
					})
				})
			}
			if a.ConfirmMinutes != nil {
				confirmLabel := i18n.T(c, "assistant_minutes_confirm")
				if len(selectedIDs) > 0 {
					confirmLabel = i18n.T(c, "assistant_minutes_create_todos", "count", fmt.Sprint(len(selectedIDs)))
				}
				kit.PrimaryBusy(c.Key("confirm"), confirmLabel, locked, busy).OnClick(func() {
					var defaultProj protocol.ProjectID
					if raw := strings.TrimSpace(st.defaultProject[entry.ID]); raw != "" {
						if parsed, err := protocol.ParseProjectID(raw); err == nil {
							defaultProj = parsed
						}
					}
					chosen := append([]uint64(nil), selectedIDs...)
					st.busyID = entry.ID
					st.attempt++
					attempt := st.attempt
					a.ConfirmMinutes(entry.ID, chosen, defaultProj, func(err error) {
						if st.attempt != attempt {
							return
						}
						st.busyID = 0
						if err != nil {
							tasks.finish(c, err, "")
							return
						}
						st.clearEntry(entry.ID)
						if len(chosen) > 0 {
							tasks.finish(c, nil, i18n.T(c, "assistant_minutes_created_toast", "count", fmt.Sprint(len(chosen))))
						} else {
							tasks.finish(c, nil, i18n.T(c, "assistant_minutes_confirmed_toast"))
						}
					})
				})
			}
		})
	})
}

func renderClosedMinutesCard(c *ui.Context, a screenActions, entry service.MeetingMinutes) {
	p, m := theme.Of(c), metricsOf(c)
	stateKey := "assistant_minutes_confirmed"
	stateTone := kit.Positive
	if entry.State == service.MeetingMinutesDismissed {
		stateKey = "assistant_minutes_dismissed"
		stateTone = kit.Neutral
	}
	ui.Column(c.Key(fmt.Sprintf("minutes-%d", entry.ID))).FillWidth().Padding(m.item, m.cardInset).Gap(kit.TitleGap).
		Radius(p.Radius).Background(subtleSurfaceFill(p)).Border(1, p.Border).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("title"), entry.Title).FontSize(kit.RowFont).TextColor(p.Foreground).
				SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			kit.Badge(c.Key("state"), i18n.T(c, stateKey), stateTone).Shrink(0)
		})
		ui.Text(c.Key("summary"), entry.Summary).FillWidth().FontSize(kit.RowFont).LineHeight(1.4).
			TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
		var createdIDs []uint64
		for _, td := range entry.Todos {
			if td.CreatedItemID != 0 {
				createdIDs = append(createdIDs, td.CreatedItemID)
			}
		}
		if len(createdIDs) > 0 {
			ui.Row(c.Key("created")).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
				for _, id := range createdIDs {
					id := id
					label := itemNumber(id)
					kit.Secondary(c.Key(id), label).OnClick(func() {
						if a.OpenTaskByID != nil {
							a.OpenTaskByID(id)
						}
					})
				}
			})
		}
	})
}

func minutesOwnerLabel(c *ui.Context, s screen, owner string) string {
	if owner == "self" {
		return i18n.T(c, "assistant_task_owner_human")
	}
	for _, r := range s.Recipients {
		if r.Key == owner {
			return r.displayName(c)
		}
	}
	return owner
}
