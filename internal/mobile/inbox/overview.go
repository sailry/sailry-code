// Package inbox maps Harness observations to immutable mobile view models.
package inbox

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
)

type Overview struct {
	Chats                         []Chat
	Bots                          []Bot
	Projects                      []wire.Object
	Connected                     bool
	Providers, Worktrees, Plugins []wire.Object
	Defaults                      wire.Object
	Archived                      []Chat
}

func (o Overview) Project(id string) wire.Object {
	for _, p := range o.Projects {
		if p["id"] == id {
			return p
		}
	}
	return nil
}

func (o Overview) Members(ch Chat) []Bot {
	if !ch.Group {
		return nil
	}
	var members []string
	for _, b := range o.Bots {
		if b.Group && b.ID == ch.BotID {
			members = b.Members
			break
		}
	}
	if ch.BotID == "" {
		for _, profile := range wire.Objects(ch.Roles, "profiles") {
			members = append(members, "role:"+wire.String(profile, "id"))
		}
	}
	var roles []Bot
	for _, b := range o.Bots {
		if !b.Group && slices.Contains(members, b.ID) {
			roles = append(roles, b)
		}
	}
	return roles
}

func (b Bot) SameMember(other Bot) bool {
	return b.ID == other.ID && b.revision == other.revision && b.Name == other.Name
}

// PermissionScope describes options the host accepts for this session.
// Unknown associations, including discussions from older hosts, are Ask only.
type PermissionScope uint8

const (
	PermissionAskOnly PermissionScope = iota
	PermissionWorkspace
	PermissionDirectory
)

// TaskMode identifies the most recent user submission. A stopped run
// still owns its mode even when its reply was replaced by a result.
type TaskMode struct {
	Turn     string
	Sequence int64
	Long     bool
}

func taskMode(run wire.Object) TaskMode {
	if run["kind"] != "task" || run["status"] == "queued" || run["notice"] == true || run["turn_origin"] != nil ||
		run["joined"] != nil || run["guidance"] != nil || run["continuation"] != nil {
		return TaskMode{}
	}
	return TaskMode{Turn: wire.String(run, "turn"), Sequence: number(run, "sequence"), Long: run["long_task"] == true}
}

type Chat struct {
	LastTask                                       TaskMode
	ID, Title, Preview, BotID, ProjectID, Worktree string
	Config, Roles                                  wire.Object
	PermissionScope                                PermissionScope
	ReadOnly, BotHistory                           bool
	Waiting                                        string
	creationOrder                                  int64
	Group, Unread, Pending, Running                bool
	Updated                                        time.Time
	revision, attention                            int64
	turn, status                                   string
}

// ContactHistory opens the existing transcript directly. Only a message
// accepted by the host can make BotHistory current again.
func (c Chat) ContactHistory() bool { return c.ReadOnly || c.BotHistory }

type Bot struct {
	Profile  wire.Object
	ID, Name string
	Group    bool
	Members  []string
	revision int64
}

func object(o wire.Object, key string) wire.Object {
	return mobile.ObjectAt(o, key)
}

func number(o wire.Object, key string) int64 {
	n, _ := wire.Integer(o[key])
	return n
}

func sessionChat(session wire.Object) (Chat, bool) {
	id := wire.String(session, "id")
	config, assoc := object(session, "config"), object(session, "association")
	if id == "" || session["state"] == "removed" || session["delegation"] != nil || config["assistant"] != nil || config["resource"] != nil {
		return Chat{}, false
	}
	project := wire.String(session, "project")
	// Dispatched project work suppresses duplicate notices but stays visible.
	if (session["silent"] == true || config["silent"] == true) && (project == "" || assoc != nil) {
		return Chat{}, false
	}
	activity := object(session, "activity")
	run, attention := object(activity, "run"), object(activity, "attention")
	chat := Chat{
		ID: id, Title: wire.String(activity, "title"), ProjectID: project, Worktree: wire.String(session, "worktree"), Config: config, Roles: object(session, "roles"),
		creationOrder: number(session, "creation_order"), revision: number(session, "revision"), attention: number(attention, "revision"),
		Unread: attention["unread"] == true, Pending: activity["waiting"] != nil, Waiting: wire.String(activity, "waiting"),
		turn: wire.String(run, "turn"), status: wire.String(run, "status"),
	}
	chat.LastTask = taskMode(run)
	chat.Running = chat.status == "running"
	if session["association"] == nil && config != nil {
		chat.PermissionScope = PermissionWorkspace
	}
	if run["turn_origin"] == nil && run["notice"] != true {
		chat.Preview = wire.String(object(object(run, "input"), "message"), "text")
	}
	stamp := number(run, "finished_ms")
	if stamp == 0 {
		stamp = number(run, "started_ms")
	}
	if stamp > 0 {
		chat.Updated = time.UnixMilli(stamp)
	}
	if assoc["namespace"] == "sailry-code" {
		key := wire.String(assoc, "id")
		// Only the two registered directory bindings support selectable
		// discussion permissions. A recipient ID alone is not a binding.
		if key != "" && project == "" && config != nil && session["project_task"] == nil && assoc["members"] == nil && assoc["channel"] == nil &&
			(assoc["kind"] == "bot_desk" && assoc["directory"] == "role" ||
				assoc["kind"] == "squad_desk" && assoc["directory"] == "team") {
			chat.PermissionScope = PermissionDirectory
		}
		switch assoc["kind"] {
		case "owner_pre_review", "owner_approval":
			return Chat{}, false
		case "bot_desk", "bot":
			chat.BotID = "role:" + key
		case "squad_desk":
			chat.BotID = "team:" + key
			chat.Group = true
		case "group_chat":
			chat.Group = key != "sailry"
		}
	}
	return chat, true
}

func projectOverview(view wire.Object) Overview {
	snapshot := object(view, "snapshot")
	out := Overview{Connected: view["connected"] == true, Defaults: object(object(snapshot, "defaults"), "config"), Plugins: wire.Objects(snapshot, "plugins"), Providers: wire.Objects(snapshot, "providers"), Worktrees: wire.Objects(snapshot, "worktrees")}
	// A full directory with no visible sessions differs from a transport
	// notification that did not carry a directory at all.
	if snapshot["sessions"] != nil {
		out.Chats = []Chat{}
	}
	titles := map[string]string{}
	for _, kind := range []string{"role", "team"} {
		for _, item := range wire.Objects(snapshot, kind+"s") {
			id := wire.String(item, "id")
			if id == "" {
				continue
			}
			bot := Bot{Profile: item, ID: kind + ":" + id, Name: wire.String(item, "name"), Group: kind == "team", revision: number(item, "revision")}
			if members, ok := item["members"].([]any); ok {
				for _, raw := range members {
					if id, ok := raw.(string); ok {
						bot.Members = append(bot.Members, "role:"+id)
					}
				}
			}
			out.Bots = append(out.Bots, bot)
			titles[bot.ID] = bot.Name
		}
	}
	trees := map[string]string{}
	for _, tree := range out.Worktrees {
		id := wire.String(tree, "project")
		if tree["main"] == true || trees[id] == "" {
			trees[id] = wire.String(tree, "id")
		}
	}
	for _, project := range wire.Objects(snapshot, "projects") {
		p := maps.Clone(project)
		id := wire.String(p, "id")
		p["worktree"], p["terminals"] = trees[id], snapshot["terminals"]
		out.Projects = append(out.Projects, p)
		titles[id] = wire.String(p, "name")
	}
	lanes := object(view, "session_lanes")
	seen := map[string]bool{}
	current := map[string]int{}
	for _, s := range wire.Objects(snapshot, "sessions") {
		chat, ok := sessionChat(s)
		if !ok || seen[chat.ID] {
			continue
		}
		seen[chat.ID] = true
		chat.Pending = chat.Pending || lanes[chat.ID] == "waiting"
		if chat.Title == "" {
			chat.Title = titles[chat.BotID]
		}
		if chat.Title == "" {
			chat.Title = titles[chat.ProjectID]
		}
		history := s["archived"] == true
		// Older hosts can list multiple active desks. Keep exactly one
		// current row even when a history entry accepts user messages.
		if !history && chat.PermissionScope == PermissionDirectory {
			if i, ok := current[chat.BotID]; ok {
				if chat.creationOrder > out.Chats[i].creationOrder {
					chat, out.Chats[i] = out.Chats[i], chat
				}
				history = true
			} else {
				current[chat.BotID] = len(out.Chats)
			}
		}
		if history {
			if chat.PermissionScope == PermissionDirectory {
				_, exists := titles[chat.BotID]
				chat.BotHistory = !chat.Group && exists
				chat.ReadOnly = !chat.BotHistory
			}
			out.Archived = append(out.Archived, chat)
			continue
		}
		out.Chats = append(out.Chats, chat)
	}
	slices.SortStableFunc(out.Archived, func(a, b Chat) int { return cmp.Compare(b.creationOrder, a.creationOrder) })
	slices.SortStableFunc(out.Chats, func(a, b Chat) int { return b.Updated.Compare(a.Updated) })
	return out
}
