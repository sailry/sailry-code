package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func invalid(message string) error {
	return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: message}
}

func fault(message string) error {
	return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: message}
}

type sshChoice struct {
	ID   protocol.SshID
	Name string
}

type requestDraft struct {
	request protocol.Request
	started bool
}

type outcomeKind string

const (
	outcomeAdmitted    outcomeKind = "admitted"
	outcomeCompleted   outcomeKind = "completed"
	outcomeNotAdmitted outcomeKind = "not_admitted"
	outcomeUnknown     outcomeKind = "unknown"
)

type requestManager struct {
	services view.Services
	mu       sync.Mutex
	drafts   map[protocol.RequestID]requestDraft
}

func newRequestManager(services view.Services) *requestManager {
	return &requestManager{
		services: services,
		drafts:   make(map[protocol.RequestID]requestDraft),
	}
}

func (r *requestManager) prepare(command protocol.Command) (protocol.RequestID, error) {
	if r.services.Prepare == nil {
		return protocol.RequestID{}, fault("database workspace is closed")
	}
	request := r.services.Prepare(command)
	if request.ID == (protocol.RequestID{}) {
		return protocol.RequestID{}, fault("database workspace is closed")
	}
	r.mu.Lock()
	r.drafts[request.ID] = requestDraft{request: request}
	r.mu.Unlock()
	return request.ID, nil
}

func (r *requestManager) prepareCommand(command protocol.Command) (protocol.RequestID, error) {
	_, action, _ := codecmd.ActionOf(command)
	switch action {
	case "query_database", "check_database", "remove_database":
		return r.prepare(command)
	case "cancel_database":
		var payload protocol.CommandCancelDatabasePayload
		if call, ok := command.Data.(*protocol.NativeModuleCall); ok && call != nil {
			if err := json.Unmarshal(call.Input, &payload); err != nil {
				return protocol.RequestID{}, invalid("invalid database cancellation target")
			}
		} else if p, ok := protocol.DataAs[protocol.CommandCancelDatabasePayload](command.Data); ok {
			payload = p
		}
		if payload.Request == (protocol.RequestID{}) {
			return protocol.RequestID{}, invalid("invalid database cancellation target")
		}
		r.mu.Lock()
		draft, exists := r.drafts[payload.Request]
		r.mu.Unlock()
		_, draftAction, _ := codecmd.ActionOf(draft.request.Command)
		if !exists || !draft.started || (draftAction != "query_database" && draftAction != "check_database") {
			return protocol.RequestID{}, invalid("database operation is not owned by this workspace")
		}
		return r.prepare(cancelCommand(payload.Request))
	default:
		return protocol.RequestID{}, invalid("command is not available in this database workspace")
	}
}

func (r *requestManager) prepareDatabase(profile protocol.DatabaseProfile, password string, testing bool) (protocol.RequestID, error) {
	var path string
	if sqlite, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](profile.Connection.Data); ok {
		path = sqlite.Path
	} else if sock, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](profile.Connection.Data); ok {
		path = sock.Path
	}
	if path == "" {
		profile.Location = nil
	} else if profile.Location == nil || profile.Location.Node == r.services.Node {
		// File-backed drafts name a path on this window's captured Node.
		// An existing path owned by a different Node is never rehomed here.
		profile.Location = &protocol.HostPath{Node: r.services.Node, Path: path}
	}
	var secret *protocol.Secret
	if password != "" {
		s := protocol.NewSecret(password)
		secret = &s
	}
	if testing {
		cmd, err := codecmd.Command("databases", "test_database", false, protocol.CommandTestDatabasePayload{
			Profile:          profile,
			ExpectedRevision: profile.Revision,
			Password:         secret,
		})
		if err != nil {
			return protocol.RequestID{}, err
		}
		return r.prepare(cmd)
	}
	return r.prepare(protocol.Command{
		Kind: "save_database",
		Data: protocol.CommandSaveDatabasePayload{
			Profile:          profile,
			ExpectedRevision: profile.Revision,
			Password:         secret,
		},
	})
}

func (r *requestManager) complete(ctx context.Context, id protocol.RequestID) (protocol.Output, *protocol.Fault, error) {
	r.mu.Lock()
	draft, ok := r.drafts[id]
	if !ok || draft.started {
		r.mu.Unlock()
		return protocol.Output{}, nil, invalid("database request draft is not dispatchable")
	}
	draft.started = true
	r.drafts[id] = draft
	r.mu.Unlock()
	settle := r.services.Settle
	if settle == nil {
		settle = r.services.Execute
	}
	if settle == nil {
		return protocol.Output{}, nil, fault("database workspace is closed")
	}
	output, err := settle(ctx, draft.request)
	if err != nil {
		f := requestFault(err)
		return protocol.Output{}, &f, nil
	}
	return output, nil, nil
}

func (r *requestManager) outcome(ctx context.Context, id protocol.RequestID) (outcomeKind, protocol.Output, *protocol.Fault, error) {
	r.mu.Lock()
	draft, ok := r.drafts[id]
	r.mu.Unlock()
	if !ok || !draft.started || r.services.Resolve == nil {
		return outcomeUnknown, protocol.Output{}, nil, fault("database request outcome is unavailable")
	}
	value, err := r.services.Resolve(ctx, draft.request)
	if err != nil {
		return outcomeUnknown, protocol.Output{}, nil, err
	}
	switch value.State {
	case "applied", "failed":
		return outcomeCompleted, value.Output, value.Fault, nil
	case "absent":
		return outcomeNotAdmitted, protocol.Output{}, nil, nil
	case "unknown", "replayable":
		return outcomeUnknown, protocol.Output{}, nil, nil
	default:
		return outcomeAdmitted, protocol.Output{}, nil, nil
	}
}

func (r *requestManager) forget(id protocol.RequestID) {
	r.mu.Lock()
	delete(r.drafts, id)
	r.mu.Unlock()
}

func (r *requestManager) read(ctx context.Context, command protocol.Command, kind string) (any, error) {
	if r.services.Prepare == nil || r.services.Execute == nil {
		return nil, fault("database workspace is closed")
	}
	output, err := r.services.Execute(ctx, r.services.Prepare(command))
	if err != nil {
		return nil, err
	}
	if output.Kind != kind {
		return nil, fmt.Errorf("unexpected database workspace response %q for %s", output.Kind, command.Kind)
	}
	return output.Data, nil
}

func (r *requestManager) listDatabases(ctx context.Context) ([]protocol.DatabaseProfile, error) {
	data, err := r.read(ctx, protocol.Command{Kind: "list_databases"}, "database_profiles")
	if err != nil {
		return nil, err
	}
	profiles, ok := protocol.DataAs[[]protocol.DatabaseProfile](data)
	if !ok {
		return nil, fault("invalid database profiles")
	}
	return profiles, nil
}

func (r *requestManager) listSsh(ctx context.Context) ([]sshChoice, error) {
	data, err := r.read(ctx, protocol.Command{Kind: "list_ssh"}, "ssh_profiles")
	if err != nil {
		return nil, err
	}
	profiles, ok := protocol.DataAs[[]protocol.SshProfile](data)
	if !ok {
		return nil, fault("invalid SSH profiles")
	}
	choices := make([]sshChoice, len(profiles))
	for i, profile := range profiles {
		choices[i] = sshChoice{ID: profile.ID, Name: profile.Name}
	}
	return choices, nil
}

func (r *requestManager) readProjects(ctx context.Context) ([]protocol.Project, error) {
	data, err := r.read(ctx, protocol.Command{Kind: "read_project_catalog"}, "project_catalog")
	if err != nil {
		return nil, err
	}
	catalog, ok := protocol.DataAs[protocol.ProjectsCatalog](data)
	if !ok {
		return nil, fault("invalid project catalog")
	}
	return catalog.Projects, nil
}

func (r *requestManager) browseDatabase(ctx context.Context, id protocol.DatabaseID, rev uint64, database *string) (protocol.DatabaseCatalog, error) {
	if r.services.Prepare == nil || r.services.Execute == nil {
		return protocol.DatabaseCatalog{}, fault("database workspace is closed")
	}
	cmd, err := codecmd.Command("databases", "browse_database", true, protocol.CommandBrowseDatabasePayload{
		Profile:          id,
		ExpectedRevision: rev,
		Database:         database,
	})
	if err != nil {
		return protocol.DatabaseCatalog{}, err
	}
	output, err := r.services.Execute(ctx, r.services.Prepare(cmd))
	if err != nil {
		return protocol.DatabaseCatalog{}, err
	}
	outcome, ok := codecmd.Decode[protocol.DatabaseOutcome](output)
	if !ok || outcome.Kind != "catalog" {
		return protocol.DatabaseCatalog{}, fault("invalid catalog response")
	}
	catalog, ok := protocol.DataAs[protocol.DatabaseCatalog](outcome.Data)
	if !ok {
		return protocol.DatabaseCatalog{}, fault("invalid catalog response")
	}
	return catalog, nil
}

func decodeCommand(kind string, payload any) (protocol.Command, error) {
	body, err := json.Marshal(map[string]any{"kind": kind, "data": payload})
	if err != nil {
		return protocol.Command{}, err
	}
	var cmd protocol.Command
	if err := json.Unmarshal(body, &cmd); err != nil {
		return protocol.Command{}, invalid("invalid database workspace command")
	}
	return cmd, nil
}

func queryCommand(profile protocol.DatabaseProfile, database *string, sqlText string, readOnly bool) (protocol.Command, error) {
	return codecmd.Command("databases", "query_database", false, protocol.CommandQueryDatabasePayload{
		Profile:          profile.ID,
		ExpectedRevision: profile.Revision,
		Database:         database,
		Sql:              sqlText,
		ReadOnly:         readOnly,
		RowLimit:         1000,
		TimeoutMs:        30000,
	})
}

func checkCommand(profile protocol.DatabaseProfile) (protocol.Command, error) {
	return codecmd.Command("databases", "check_database", false, protocol.CommandCheckDatabasePayload{
		Profile:          profile.ID,
		ExpectedRevision: profile.Revision,
	})
}

func removeCommand(profile protocol.DatabaseProfile) (protocol.Command, error) {
	return decodeCommand("remove_database", map[string]any{
		"profile":           profile.ID,
		"expected_revision": profile.Revision,
	})
}

func cancelCommand(target protocol.RequestID) protocol.Command {
	return codecmd.MustCommand("databases", "cancel_database", false, protocol.CommandCancelDatabasePayload{Request: target})
}

func requestFault(err error) protocol.Fault {
	var pointer *protocol.Fault
	var value protocol.Fault
	switch {
	case errors.As(err, &pointer) && pointer != nil:
		return *pointer
	case errors.As(err, &value):
		return value
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "database request outcome was not observed"}
	default:
		return protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: err.Error()}
	}
}

func failureKey(err *protocol.Fault) string {
	if err == nil {
		return "db_failed"
	}
	switch err.Code {
	case protocol.ErrorCodeOutcomeUnknown:
		return "db_unknown"
	case protocol.ErrorCodeRevisionConflict, protocol.ErrorCodeNotFound:
		return "db_conflict"
	case protocol.ErrorCodeUnavailable:
		return "db_unavailable"
	case protocol.ErrorCodePermissionDenied:
		if strings.Contains(err.Message, "SSH") {
			return "db_ssh_verify"
		}
		return "db_denied"
	default:
		return "db_failed"
	}
}
