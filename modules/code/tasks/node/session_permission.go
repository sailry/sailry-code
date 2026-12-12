package tasksnode

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// This capability must both freeze the permission at admission and prevent
// the input from joining another turn as guidance without its own guard.
// Plain QueueModuleTurn provides neither isolation guarantee.
type permissionedTurnHost interface {
	QueueModuleTurnWithPermission(context.Context, native.ModuleTurn, protocol.Permission) (protocol.TurnID, error)
}

const taskPermissionSender = "system:task_permission:"

// Bind the input to its original durable claim as well as its permission.
// Reassigning the task to a different owner at the same level is not consent.
func taskClaimDigest(item assistant.Item, body string) string {
	claim := []string{item.Node.String(), item.Project.String(), item.WorkID.String(), item.WorkExecutor, item.Session.String(), item.SourceGroup, item.Owner, item.Assignment.String(), body}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q", claim))))
}

func (s *BoardService) queueTaskSessionTurn(ctx context.Context, host native.Host, item assistant.Item, turn native.ModuleTurn) (protocol.TurnID, error) {
	if host == nil || s == nil || s.store == nil {
		return protocol.TurnID{}, permissionDenied("task permission authority is unavailable")
	}
	if item.ID == 0 || item.Node != host.LocalNodeID() || item.Assignment == (protocol.SessionID{}) || turn.Session != item.Assignment || executionNodeFor(item) != host.LocalNodeID() {
		return protocol.TurnID{}, permissionDenied("open the task on its execution node")
	}
	atomic, ok := host.(permissionedTurnHost)
	if !ok {
		return protocol.TurnID{}, isolatedTaskTurnUnavailable()
	}
	if err := host.CheckProjectAccess(ctx, item.Project, true); err != nil {
		return protocol.TurnID{}, err
	}
	if err := host.CheckSessionAccess(ctx, item.Assignment); err != nil {
		return protocol.TurnID{}, err
	}
	expected, err := s.reusedTaskPermission(ctx, host, item)
	if err != nil {
		return protocol.TurnID{}, err
	}
	turn.Message.ExternalSender = &protocol.ConversationExternalSender{ExternalID: fmt.Sprintf("%s%d:%s:%s", taskPermissionSender, item.ID, expected, taskClaimDigest(item, turn.Message.Text)), Channel: "Tasks"}
	admitted, err := atomic.QueueModuleTurnWithPermission(ctx, turn, expected)
	if err == nil && admitted == (protocol.TurnID{}) {
		return admitted, invalidCall("execution node returned no queued turn")
	}
	return admitted, err
}

func (s *BoardService) guideTaskSessionTurn(ctx context.Context, host native.Host, item assistant.Item, turn native.ModuleTurn) (protocol.TurnID, bool, error) {
	if host == nil || s == nil || s.store == nil {
		return protocol.TurnID{}, false, permissionDenied("task permission authority is unavailable")
	}
	if item.ID == 0 || item.Node != host.LocalNodeID() || item.Assignment == (protocol.SessionID{}) || turn.Session != item.Assignment || executionNodeFor(item) != host.LocalNodeID() {
		return protocol.TurnID{}, false, permissionDenied("open the task on its execution node")
	}
	guidanceHost, ok := host.(native.TaskTurnGuidanceHost)
	if !ok {
		return protocol.TurnID{}, false, &protocol.Fault{
			Code:    protocol.ErrorCodeBusy,
			Message: fmt.Sprintf("task #%d session is currently running; wait for it to finish or stop it first", item.ID),
		}
	}
	if err := host.CheckProjectAccess(ctx, item.Project, true); err != nil {
		return protocol.TurnID{}, false, err
	}
	if err := host.CheckSessionAccess(ctx, item.Assignment); err != nil {
		return protocol.TurnID{}, false, err
	}
	expected, err := s.reusedTaskPermission(ctx, host, item)
	if err != nil {
		return protocol.TurnID{}, false, err
	}
	turn.Message.ExternalSender = &protocol.ConversationExternalSender{ExternalID: fmt.Sprintf("%s%d:%s:%s", taskPermissionSender, item.ID, expected, taskClaimDigest(item, turn.Message.Text)), Channel: "Tasks"}
	admitted, guided, err := guidanceHost.GuideModuleTurnWithPermission(ctx, turn, expected)
	if err == nil && admitted == (protocol.TurnID{}) {
		return admitted, guided, invalidCall("execution node returned no queued turn")
	}
	return admitted, guided, err
}

func isolatedTaskTurnUnavailable() error {
	return permissionDenied("this Node cannot isolate a task follow-up from conversation guidance; the input was not queued")
}

func taskPermissionRank(p protocol.Permission) int {
	switch p {
	case protocol.PermissionAsk:
		return 0
	case protocol.PermissionProject:
		return 1
	case protocol.PermissionSmart:
		return 2
	case protocol.PermissionFull:
		return 3
	default:
		return 0
	}
}

func minTaskPermission(a, b protocol.Permission) protocol.Permission {
	if taskPermissionRank(b) < taskPermissionRank(a) {
		if b == protocol.PermissionProject {
			return protocol.PermissionAsk
		}
		return b
	}
	return a
}

func (s *BoardService) reusedTaskPermission(ctx context.Context, host native.Host, item assistant.Item) (protocol.Permission, error) {
	perm, err := s.boundTaskPermission(ctx, host, item)
	if err != nil {
		return "", err
	}
	if perm == "" {
		// Legacy local tasks can only continue in a separately captured Ask turn.
		perm = protocol.PermissionAsk
	}
	if host != nil && item.Assignment != (protocol.SessionID{}) {
		if sess, serr := host.ReadSession(ctx, item.Assignment); serr == nil && sess.Config.Permission != "" {
			perm = minTaskPermission(perm, sess.Config.Permission)
		}
	}
	return perm, nil
}

func (s *BoardService) boundTaskPermission(ctx context.Context, host native.Host, item assistant.Item) (protocol.Permission, error) {
	// SourceGroup is retained from dispatch. In contrast, Owner is a mutable
	// board label, and a model executor does not mean the task was admitted
	// without an override: the project lead or default Bot can dispatch it.
	if key := item.SourceGroup; key != "" {
		if key == assistant.LeadDefaultGroup {
			return readTaskContactPermission(ctx, host, key)
		}
		raw, ok := strings.CutPrefix(key, "team:")
		var team protocol.TeamID
		if !ok || team.UnmarshalText([]byte(raw)) != nil || team == (protocol.TeamID{}) || team.String() != raw {
			return "", permissionDenied("invalid task permission authority")
		}
		return readTaskContactPermission(ctx, host, key)
	}
	// Match ProjectWorkDefaults: the frozen executor team/role precedes a
	// source conversation's charter or default Bot, even if both are present.
	if item.WorkID != (protocol.RequestID{}) && item.WorkRevision != 0 {
		key := item.WorkExecutor
		if raw, ok := strings.CutPrefix(key, "role:"); ok {
			var id protocol.RoleID
			if id.UnmarshalText([]byte(raw)) != nil || id == (protocol.RoleID{}) || id.String() != raw {
				return "", permissionDenied("invalid task executor authority")
			}
			return readTaskContactPermission(ctx, host, key)
		}
		if raw, ok := strings.CutPrefix(key, "team:"); ok {
			var id protocol.TeamID
			if id.UnmarshalText([]byte(raw)) != nil || id == (protocol.TeamID{}) || id.String() != raw {
				return "", permissionDenied("invalid task executor authority")
			}
			return readTaskContactPermission(ctx, host, key)
		}
	}
	if item.Session != (protocol.SessionID{}) {
		source, err := host.ReadSession(ctx, item.Session)
		if err != nil || source.ID != item.Session || source.Archived {
			return "", permissionDenied("the original task discussion is unavailable")
		}
		if source.Association == nil {
			return "", nil // Ordinary discussion; no durable managed authority.
		}
		if project, ok := source.Association.ProjectLeadID(); ok {
			if project != item.Project {
				return "", permissionDenied("the task discussion is bound to a different project")
			}
			charter, found, err := s.store.ReadCharter(project)
			if err == nil && found && charter.Session == item.Session && sessionMatchesBoundCharter(source, charter) == nil {
				return readTaskContactPermission(ctx, host, charter.Lead)
			}
			return "", permissionDenied("the task's project lead binding is no longer valid")
		}
		if activeSailryDiscussion(source) {
			chat, err := s.store.ReadSailryChat()
			if err == nil && chat.Session == source.ID {
				return readTaskContactPermission(ctx, host, assistant.LeadBot)
			}
			return "", permissionDenied("the default Bot discussion is no longer bound to this task")
		}
		return "", nil
	}
	// The original charter/default-Bot authority (or an absence of overrides)
	// is not recorded on older model cards. Neither today's charter nor a Full
	// execution session proves that this task may continue autonomously.
	return "", nil
}

// Harness invokes this hook on the immutable captured turn before it creates
// the model or exposes tools. A concurrent config change or contact downgrade
// after admission must fail here, never run under another permission.
func (module) ModelContextForTurn(ctx context.Context, host native.Host, inv *native.AgentInvocation) ([]string, error) {
	if inv != nil && host != nil && codeContact(inv.Session.Association) {
		if _, hasBot := native.ServiceFor(host, bot.ModuleID); !hasBot {
			owner, err := liveContact(ctx, host, inv)
			if err != nil {
				return nil, nil
			}
			return taskPromptContributor(ctx, host, inv, bot.ContactInfo{
				Key:           owner.key,
				Speaker:       owner.speaker,
				IsGroupLead:   owner.isGroupLead,
				GroupObserver: owner.groupObserver,
			})
		}
	}
	if inv == nil {
		return nil, nil
	}
	referencedTaskCtx := func() []string {
		if host == nil || inv.ProjectTask == nil || inv.Session.Project == nil || *inv.Session.Project == (protocol.ProjectID{}) || inv.Session.Delegation != nil {
			return nil
		}
		if svc, ok := boardServiceFor(host); ok && svc != nil && svc.store != nil {
			if block := referencedTasksContextBlock(svc, host, *inv.Session.Project, inv.Message.Text); block != "" {
				return []string{block}
			}
		}
		return nil
	}
	if !(hasAssistantTurnOrigin(inv, taskAnswerOrigin().Label) || hasAssistantTurnOrigin(inv, taskFollowUpOrigin().Label) || hasAssistantTurnOrigin(inv, preReviewReworkOrigin().Label)) {
		return referencedTaskCtx(), nil
	}
	if inv.Message.ExternalSender == nil {
		return nil, permissionDenied("missing task permission binding")
	}
	binding, ok := strings.CutPrefix(inv.Message.ExternalSender.ExternalID, taskPermissionSender)
	if !ok {
		return nil, permissionDenied("missing task permission binding")
	}
	if _, ok := host.(permissionedTurnHost); !ok {
		return nil, isolatedTaskTurnUnavailable()
	}
	idRaw, binding, ok := strings.Cut(binding, ":")
	expected, digest, hasClaim := strings.Cut(binding, ":")
	id, err := strconv.ParseUint(idRaw, 10, 64)
	if err != nil || !ok || !hasClaim || id == 0 {
		return nil, permissionDenied("invalid task permission binding")
	}
	if host == nil {
		return nil, permissionDenied("task permission authority is unavailable")
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return nil, permissionDenied("task permission authority is unavailable")
	}
	item, found, err := svc.store.Item(id)
	if err != nil {
		return nil, err
	}
	if !found || item.Status != assistant.InProgress || item.Node != host.LocalNodeID() || item.Assignment != inv.Session.ID || executionNodeFor(item) != host.LocalNodeID() || string(inv.Turn.Config.Permission) != expected || taskClaimDigest(item, inv.Message.Text) != digest {
		return nil, permissionDenied("task or captured execution permission changed; review the session settings before retrying")
	}
	if err := host.CheckProjectAccess(ctx, item.Project, true); err != nil {
		return nil, err
	}
	if err := host.CheckSessionAccess(ctx, item.Assignment); err != nil {
		return nil, err
	}
	// Harness rechecks the live session ceiling before invoking the product
	// provider; the module owns the separate task claim and Bot authority.
	live, err := svc.reusedTaskPermission(ctx, host, item)
	if err != nil || live != inv.Turn.Config.Permission {
		return nil, permissionDenied("execution permission changed before this turn started")
	}
	return referencedTaskCtx(), nil
}
