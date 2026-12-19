package inbox

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// MaxAttachments matches the host's conversation input limit.
const MaxAttachments = 8

// ErrMissingReceipt means admission may have succeeded without an
// identifiable turn. Never infer that a fresh submission is safe.
var ErrMissingReceipt = errors.New("missing turn receipt")

func command(kind string, data wire.Object) wire.Object {
	return wire.Object{"kind": kind, "data": data}
}

// Draft contains the text and staged host references captured at send time.
type Draft struct {
	LongTask bool
	Text     string
	Files    []Attachment
	Mentions []Bot
	Config   wire.Object
	Worktree string
}

// Mentioned checks that an explicitly selected label still appears as a
// complete mention after the user edits the draft.
func (b Bot) Mentioned(text string) bool {
	if b.Name == "" {
		return false
	}
	for {
		before, after, found := strings.Cut(text, "@"+b.Name)
		if !found {
			return false
		}
		prev, _ := utf8.DecodeLastRuneInString(before)
		next, _ := utf8.DecodeRuneInString(after)
		if (before == "" || unicode.IsSpace(prev) || unicode.IsPunct(prev)) &&
			(after == "" || unicode.IsSpace(next) || unicode.IsPunct(next) && next != '_') {
			return true
		}
		text = after
	}
}

func (d Draft) input() (wire.Object, error) {
	if strings.TrimSpace(d.Text) == "" && len(d.Files) == 0 {
		return nil, errors.New("empty message")
	}
	if len(d.Files) > MaxAttachments {
		return nil, errors.New("too many attachments")
	}
	ids := make([]string, 0, len(d.Files))
	for _, file := range d.Files {
		id := wire.String(file.Item, "id")
		if id == "" {
			return nil, errors.New("invalid attachment")
		}
		ids = append(ids, id)
	}
	body := wire.Object{"text": d.Text, "attachments": ids}
	if d.LongTask {
		body["long_task"] = true
	}
	if len(d.Mentions) > 0 {
		refs := []wire.Object{}
		for _, b := range d.Mentions {
			id, ok := strings.CutPrefix(b.ID, "role:")
			if !ok || id == "" || b.revision < 1 || !b.Mentioned(d.Text) {
				return nil, errors.New("invalid mention")
			}
			refs = append(refs, wire.Object{"label": b.Name, "target": wire.Object{"kind": "agent", "data": wire.Object{"id": id, "revision": b.revision}}})
		}
		body["references"] = refs
	}
	return body, nil
}

func receipt(result wire.Object, session string) (wire.Object, error) {
	data := object(result, "data")
	id := wire.String(data, "session")
	if result["kind"] != "queued_turn" || id == "" || (session != "" && id != session) || wire.String(data, "id") == "" || number(data, "revision") < 1 {
		return nil, ErrMissingReceipt
	}
	return data, nil
}

// Check only queries the retained request. A successful lookup can also
// recover a session created while the phone was off the network.
func Check(ctx context.Context, client wire.Client, chat Chat, request string) (Chat, error) {
	resolver, ok := client.(interface {
		Resolve(context.Context, string) (wire.Object, error)
	})
	if !ok || request == "" {
		return Chat{}, errors.New("missing turn request")
	}
	result, err := resolver.Resolve(ctx, request)
	if err != nil {
		return Chat{}, err
	}
	turn, err := receipt(result, chat.ID)
	if err != nil {
		return Chat{}, err
	}
	return accepted(chat, turn), nil
}

func accepted(chat Chat, turn wire.Object) Chat {
	chat.ID, chat.revision = wire.String(turn, "session"), number(turn, "revision")
	chat.turn, chat.status = wire.String(turn, "id"), "queued"
	return chat
}

func executeAdmission(ctx context.Context, client wire.Client, cmd wire.Object, onID func(string)) (wire.Object, error) {
	s, ok := client.(sender)
	if onID == nil || !ok {
		return client.Command(ctx, cmd)
	}
	request, err := s.Prepare(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if request == "" {
		return nil, errors.New("missing prepared command")
	}
	if id := preparedID(request); id != "" {
		onID(id)
	}
	return s.Execute(ctx, request)
}

func admit(ctx context.Context, client wire.Client, cmd wire.Object, session string, onID func(string)) (wire.Object, error) {
	result, err := executeAdmission(ctx, client, cmd, onID)
	if err != nil {
		// A lost reply does not imply failed admission. Look up the original
		// request once; never issue a second command with a fresh identity.
		var fault *wire.CommandError
		resolver, ok := client.(interface {
			Resolve(context.Context, string) (wire.Object, error)
		})
		if !ok || !errors.As(err, &fault) || fault.Fault.Code != "outcome_unknown" || fault.Released || fault.Request == "" || ctx.Err() != nil {
			return nil, err
		}
		result, err = resolver.Resolve(ctx, fault.Request)
		if err != nil {
			var lookup *wire.CommandError
			if errors.As(err, &lookup) && lookup.Released {
				return nil, err
			}
			return nil, fault
		}
	}
	return receipt(result, session)
}

// Create atomically sends the first message and opens a new session. No empty
// session is created when a user backs out of the local draft.
func Create(ctx context.Context, client wire.Client, overview Overview, botID, projectID, text string) (Chat, error) {
	return Start(ctx, client, overview, Chat{BotID: botID, ProjectID: projectID}, Draft{Text: text})
}

func Start(ctx context.Context, client wire.Client, overview Overview, chat Chat, draft Draft) (Chat, error) {
	botID, projectID := chat.BotID, chat.ProjectID
	message, err := draft.input()
	if err != nil || chat.ID != "" || botID != "" && projectID != "" {
		return Chat{}, errors.New("invalid conversation draft")
	}
	chat.Preview = draft.Text
	data := wire.Object{"message": message, "execution": "model"}
	if draft.Config != nil {
		data["config"] = draft.Config
		data["use_explicit_config"] = true
		chat.Config = draft.Config
	}
	for _, bot := range overview.Bots {
		if !bot.Group {
			data["execution"] = "team"
		}
		if bot.ID != botID || botID == "" {
			continue
		}
		kind, key, _ := strings.Cut(bot.ID, ":")
		if key == "" || bot.revision < 1 || (kind != "team" && kind != "role") || (kind == "team") != bot.Group {
			return Chat{}, errors.New("invalid assistant reference")
		}
		association := "bot_desk"
		if bot.Group {
			association = "squad_desk"
		}
		data["execution"] = "team"
		data[kind] = wire.Object{"id": key, "revision": bot.revision}
		data["association"] = wire.Object{"namespace": "sailry-code", "kind": association, "id": key, "directory": kind}
		chat.Title, chat.Group = bot.Name, bot.Group
		break
	}
	if botID != "" && data["association"] == nil {
		return Chat{}, errors.New("assistant unavailable")
	}
	if projectID != "" {
		for _, p := range overview.Projects {
			if p["id"] == projectID {
				data["project"], data["worktree"] = projectID, wire.String(p, "worktree")
				if draft.Worktree != "" && draft.Worktree != data["worktree"] {
					data["worktree"] = nil
					for _, tree := range overview.Worktrees {
						if tree["project"] == projectID && tree["id"] == draft.Worktree {
							data["worktree"] = draft.Worktree
							break
						}
					}
				}
				chat.Worktree = wire.String(data, "worktree")
				chat.Title = wire.String(p, "name")
				break
			}
		}
		if wire.String(data, "worktree") == "" {
			return Chat{}, errors.New("project workspace unavailable")
		}
	}
	// The node resolves model defaults and per-role settings at admission.
	turn, err := admit(ctx, client, command("start_session", data), "", nil)
	if err != nil {
		return Chat{}, err
	}
	return accepted(chat, turn), nil
}

func Send(ctx context.Context, client wire.Client, chat Chat, text string) error {
	return Submit(ctx, client, chat, Draft{Text: text})
}

func Submit(ctx context.Context, client wire.Client, chat Chat, draft Draft) error {
	_, err := SubmitTurn(ctx, client, chat, draft)
	return err
}

// SubmitTurn keeps the receipt identity until the watch catches up.
func SubmitTurn(ctx context.Context, client wire.Client, chat Chat, draft Draft) (Chat, error) {
	return SubmitTurnWithID(ctx, client, chat, draft, nil)
}

// SubmitTurnWithID calls onID synchronously before Execute when the client
// supports prepared requests and exposes a public ID. Match it against the
// queue item's request field, not the private request used by Check.
func SubmitTurnWithID(ctx context.Context, client wire.Client, chat Chat, draft Draft, onID func(string)) (Chat, error) {
	cmd, err := submission(chat, draft)
	if err != nil {
		return Chat{}, err
	}
	turn, err := admit(ctx, client, cmd, chat.ID, onID)
	if err != nil {
		return Chat{}, err
	}
	return accepted(chat, turn), nil
}

// ReceiptTurn identifies a turn returned by Start, SubmitTurn or Check.
func (c Chat) ReceiptTurn() string { return c.turn }

func submission(chat Chat, draft Draft) (wire.Object, error) {
	message, err := draft.input()
	if err != nil || chat.ID == "" || chat.revision < 1 {
		return nil, errors.New("invalid conversation input")
	}
	data := wire.Object{"session": chat.ID, "expected_revision": chat.revision, "message": message}
	kind := "submit_turn"
	if chat.status == "running" || chat.status == "stopping" || chat.status == "queued" {
		kind = "queue_turn"
		data["auto_start"] = true
	}
	return command(kind, data), nil
}

// Stop only targets runs observed by the caller. Do not fetch a later run.
func Stop(ctx context.Context, client wire.Client, chat Chat, turns ...string) error {
	if len(turns) == 0 && chat.status == "running" {
		turns = []string{chat.turn}
	}
	if chat.ID == "" || len(turns) == 0 {
		return errors.New("no active turn")
	}
	stopped := map[string]bool{}
	for _, turn := range turns {
		if turn == "" {
			return errors.New("missing turn")
		}
		if stopped[turn] {
			continue
		}
		stopped[turn] = true
		if _, err := client.Command(ctx, command("stop_turn", wire.Object{"turn": turn})); err != nil {
			return err
		}
	}
	return nil
}
