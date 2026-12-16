package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func engineeringIssueID(s assistant.ProjectSource, ref protocol.ExternalRef) (string, bool) {
	if ref.Provider != s.Kind.Provider() || ref.Kind != "issue" {
		return "", false
	}
	id, ok := strings.CutPrefix(ref.ID, engineeringRefPrefix(s))
	if !ok || !validSourcePathSegment(id) {
		return "", false
	}
	switch s.Kind {
	case assistant.SourceKindGitLabProject, assistant.SourceKindBitbucketRepo, assistant.SourceKindGiteaRepo:
		return id, allDigits(id)
	case assistant.SourceKindTencentDocs, assistant.SourceKindDingTable, assistant.SourceKindWeComTable, assistant.SourceKindBitable, assistant.SourceKindGiteeRepo, assistant.SourceKindLinearTeam:
		return id, true
	case assistant.SourceKindJiraProject:
		return id, strings.HasPrefix(strings.ToUpper(id), strings.ToUpper(s.JiraProjectKey)+"-")
	default:
		return "", false
	}
}

func linearMutationOK(body []byte) bool {
	var v struct {
		Errors []json.RawMessage
		Data   map[string]struct{ Success bool }
	}
	if json.Unmarshal(body, &v) != nil || len(v.Errors) > 0 || len(v.Data) != 1 {
		return false
	}
	for _, payload := range v.Data {
		return payload.Success
	}
	return false
}

type engineeringWrite struct {
	method, endpoint string
	body             any
}

func jiraIssueVersion(ctx context.Context, host native.Host, src assistant.ProjectSource, base, id string) (string, bool, error) {
	for _, version := range []string{"3", "2"} {
		endpoint := base + "/rest/api/" + version + "/issue/" + url.PathEscape(id)
		resp, err := connectorHTTPWithTimeout(ctx, host, src.Account, native.HTTPRequest{Method: http.MethodGet, URL: endpoint + "?fields=project,status"})
		if err != nil {
			return "", false, err
		}
		if version == "3" && (resp.StatusCode == 404 || resp.StatusCode == 405) {
			continue
		}
		var issue struct {
			Key    string
			Fields struct {
				Project struct{ Key string }
				Status  struct{ StatusCategory struct{ Key string } }
			}
		}
		if resp.StatusCode != 200 || json.Unmarshal(resp.Body, &issue) != nil || !strings.EqualFold(issue.Key, id) || !strings.EqualFold(issue.Fields.Project.Key, src.JiraProjectKey) {
			return "", false, errors.New("Jira issue is unavailable in this project")
		}
		return version, issue.Fields.Status.StatusCategory.Key == "done", nil
	}
	return "", false, errors.New("Jira issue lookup unavailable")
}

func jiraDoneTransition(ctx context.Context, h native.Host, s assistant.ProjectSource, endpoint string) (string, error) {
	resp, err := connectorHTTPWithTimeout(ctx, h, s.Account, native.HTTPRequest{Method: http.MethodGet, URL: endpoint})
	if err != nil {
		return "", err
	}
	var v struct {
		Transitions []struct {
			ID string
			To struct{ StatusCategory struct{ Key string } }
		}
	}
	if resp.StatusCode != 200 || json.Unmarshal(resp.Body, &v) != nil {
		return "", errors.New("Jira transitions unavailable")
	}
	for _, t := range v.Transitions {
		if t.To.StatusCategory.Key == "done" && t.ID != "" {
			return t.ID, nil
		}
	}
	return "", errors.New("Jira has no available transition to Done")
}

func linearIssueTarget(ctx context.Context, h native.Host, s assistant.ProjectSource, base, id string) (string, error) {
	body := graphRequest("query($id:String!){issue(id:$id){id team{key states{nodes{id type position}}}}}", map[string]any{"id": id})
	resp, err := connectorHTTPWithTimeout(ctx, h, s.Account, native.HTTPRequest{Method: http.MethodPost, URL: base, Headers: map[string]string{"Content-Type": "application/json"}, Body: body})
	if err != nil {
		return "", err
	}
	var t struct {
		Errors []json.RawMessage
		Data   struct {
			Issue struct {
				ID   string
				Team struct {
					Key    string
					States struct {
						Nodes []struct {
							ID, Type string
							Position float64
						}
					}
				}
			}
		}
	}
	if resp.StatusCode != 200 || json.Unmarshal(resp.Body, &t) != nil || len(t.Errors) > 0 || t.Data.Issue.ID != id || !strings.EqualFold(t.Data.Issue.Team.Key, s.LinearTeamKey) {
		return "", errors.New("Linear issue is unavailable in this team")
	}
	var first string
	var position float64
	for _, state := range t.Data.Issue.Team.States.Nodes {
		if state.Type == "completed" && (first == "" || state.Position < position) {
			first, position = state.ID, state.Position
		}
	}
	return first, nil
}

func writeEngineeringFeedback(ctx context.Context, h native.Host, store *assistant.Store, s assistant.ProjectSource, base string, p sourceSyncBackPayload, kind protocol.TaskFeedbackKind) error {
	id, ok := engineeringIssueID(s, p.Ref)
	if !ok || !twoWayActionNeeded(s, p.Ref, kind) {
		return nil
	}
	repo := url.PathEscape(s.Owner) + "/" + url.PathEscape(s.Repo)
	n := url.PathEscape(id)
	step := sourceSyncStepKey(p.EventKey, s.ID, p.Ref.ID, "comment")
	message := formatGitHubSyncComment(p) + "\n\n<!-- sailry-work:" + step.id + " -->"
	comment := engineeringWrite{method: http.MethodPost, body: map[string]string{"body": message}}
	closeIssue := engineeringWrite{method: http.MethodPatch, body: map[string]string{"state": "closed"}}
	finish := kind == protocol.TaskFeedbackAccepted && s.TwoWay.CloseIssueOnDone
	var transitionEndpoint string
	var alreadyDone bool
	switch s.Kind {
	case assistant.SourceKindTencentDocs, assistant.SourceKindDingTable, assistant.SourceKindWeComTable:
		comment = tableUpdate(s, base, id, formatGitHubSyncComment(p))
	case assistant.SourceKindBitable:
		comment = engineeringWrite{method: http.MethodPut, endpoint: bitableRecords(base, s) + "/" + n, body: map[string]any{"fields": map[string]string{s.ResultField: formatGitHubSyncComment(p)}}}
	case assistant.SourceKindGiteeRepo:
		comment.endpoint = base + "/repos/" + repo + "/issues/" + n + "/comments"
		closeIssue.endpoint = base + "/repos/" + url.PathEscape(s.Owner) + "/issues/" + n
		closeIssue.body = map[string]string{"repo": s.Repo, "state": "closed"}
	case assistant.SourceKindGiteaRepo:
		closeIssue.endpoint = base + "/api/v1/repos/" + repo + "/issues/" + n
		comment.endpoint = closeIssue.endpoint + "/comments"
	case assistant.SourceKindGitLabProject:
		closeIssue.endpoint = base + "/api/v4/projects/" + url.PathEscape(s.GitLabProjectPath) + "/issues/" + n
		closeIssue.method = http.MethodPut
		closeIssue.body = map[string]string{"state_event": "close"}
		comment.endpoint = closeIssue.endpoint + "/notes"
	case assistant.SourceKindBitbucketRepo:
		closeIssue.endpoint = base + "/repositories/" + repo + "/issues/" + n
		closeIssue.method = http.MethodPut
		closeIssue.body = map[string]string{"state": "resolved"}
		comment.endpoint = closeIssue.endpoint + "/comments"
		comment.body = map[string]any{"content": map[string]string{"raw": message}}
	case assistant.SourceKindLinearTeam:
		state, err := linearIssueTarget(ctx, h, s, base, id)
		if err != nil {
			recordSyncError(store, s, err)
			return err
		}
		comment.endpoint, closeIssue.endpoint = base, base
		comment.body = json.RawMessage(graphRequest("mutation($input:CommentCreateInput!){commentCreate(input:$input){success}}", map[string]any{"input": map[string]string{"issueId": id, "body": message}}))
		closeIssue.method = http.MethodPost
		if state != "" {
			closeIssue.body = json.RawMessage(graphRequest("mutation($id:String!,$input:IssueUpdateInput!){issueUpdate(id:$id,input:$input){success}}", map[string]any{"id": id, "input": map[string]string{"stateId": state}}))
		} else {
			closeIssue.body = nil
		}
	case assistant.SourceKindJiraProject:
		version, done, err := jiraIssueVersion(ctx, h, s, base, id)
		if err != nil {
			recordSyncError(store, s, err)
			return err
		}
		issue := base + "/rest/api/" + version + "/issue/" + n
		comment.endpoint = issue + "/comment"
		if version == "3" {
			paragraph := map[string]any{"type": "paragraph", "content": []any{map[string]string{"type": "text", "text": message}}}
			comment.body = map[string]any{"body": map[string]any{"version": 1, "type": "doc", "content": []any{paragraph}}}
		}
		transitionEndpoint = issue + "/transitions"
		alreadyDone = done
	default:
		return nil
	}
	run := func(step syncStep, w engineeringWrite, label string) (error, bool) {
		body, err := json.Marshal(w.body)
		if err != nil {
			return err, true
		}
		req := native.HTTPRequest{Method: w.method, URL: w.endpoint, Body: body, Headers: map[string]string{"Content-Type": "application/json", "Accept": "application/json"}}
		return runSyncHTTP(ctx, h, store, s, step, s.Kind.Provider()+" "+label, req)
	}
	if (kind == protocol.TaskFeedbackAccepted && s.TwoWay.CommentOnDone) || (kind == protocol.TaskFeedbackDelivered && s.TwoWay.CommentOnDelivered) {
		if err, stop := run(step, comment, "comment"); stop {
			return err
		}
	}
	if finish {
		closeStep := sourceSyncStepKey(p.EventKey, s.ID, p.Ref.ID, "close")
		if alreadyDone {
			if _, err := store.ReserveSync(closeStep.id); err != nil {
				return err
			}
			return store.FinishSync(s, closeStep.id, "succeeded", closeStep.target)
		}
		if transitionEndpoint != "" {
			transition, err := jiraDoneTransition(ctx, h, s, transitionEndpoint)
			if err != nil {
				recordSyncError(store, s, err)
				return err
			}
			closeIssue = engineeringWrite{http.MethodPost, transitionEndpoint, map[string]any{"transition": map[string]string{"id": transition}}}
		}
		if closeIssue.body == nil {
			err := fmt.Errorf("%s has no completed workflow state", s.Kind.Provider())
			recordSyncError(store, s, err)
			return err
		}
		if err, stop := run(closeStep, closeIssue, "close"); stop {
			return err
		}
	}
	return nil
}

// Recover only from evidence on the original issue. A missing marker or an
// unreadable response keeps the request reserved for inspection.
func observeEngineeringWrite(ctx context.Context, h native.Host, s assistant.ProjectSource, req native.HTTPRequest, marker string) bool {
	if s.Kind.TableSource() && s.Kind != assistant.SourceKindBitable {
		return observedTableUpdate(ctx, h, s, req)
	}
	endpoint := req.URL
	if s.Kind == assistant.SourceKindLinearTeam {
		var mutation struct {
			Variables struct {
				ID    string
				Input struct{ IssueID, StateID string }
			}
		}
		if json.Unmarshal(req.Body, &mutation) != nil {
			return false
		}
		id := mutation.Variables.ID
		if id == "" {
			id = mutation.Variables.Input.IssueID
		}
		if !validSourcePathSegment(id) {
			return false
		}
		body := graphRequest("query($id:String!){issue(id:$id){id team{key} state{id} comments(last:100){nodes{body}}}}", map[string]any{"id": id})
		var observed struct {
			Errors []json.RawMessage
			Data   struct {
				Issue struct {
					ID       string
					Team     struct{ Key string }
					State    struct{ ID string }
					Comments struct{ Nodes []struct{ Body string } }
				}
			}
		}
		r, err := connectorHTTPWithTimeout(ctx, h, s.Account, native.HTTPRequest{Method: http.MethodPost, URL: endpoint, Body: body, Headers: map[string]string{"Content-Type": "application/json"}})
		if err != nil || r.StatusCode != 200 || json.Unmarshal(r.Body, &observed) != nil || len(observed.Errors) > 0 || observed.Data.Issue.ID != id || !strings.EqualFold(observed.Data.Issue.Team.Key, s.LinearTeamKey) {
			return false
		}
		if mutation.Variables.Input.StateID != "" {
			return observed.Data.Issue.State.ID == mutation.Variables.Input.StateID
		}
		for _, note := range observed.Data.Issue.Comments.Nodes {
			if strings.Contains(note.Body, marker) {
				return true
			}
		}
		return false
	}
	isTransition := s.Kind == assistant.SourceKindJiraProject && strings.HasSuffix(endpoint, "/transitions")
	if isTransition {
		endpoint = strings.TrimSuffix(endpoint, "/transitions") + "?fields=status,project"
	}
	if s.Kind == assistant.SourceKindGiteeRepo && req.Method == http.MethodPatch {
		i := strings.LastIndex(endpoint, "/issues/")
		if i < 0 {
			return false
		}
		endpoint = endpoint[:i] + "/" + url.PathEscape(s.Repo) + endpoint[i:]
	}
	if req.Method == http.MethodPost {
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		switch s.Kind {
		case assistant.SourceKindGiteeRepo:
			endpoint += sep + "order=desc&per_page=100"
		case assistant.SourceKindBitbucketRepo:
			endpoint += sep + "sort=-created_on&pagelen=100"
		case assistant.SourceKindJiraProject:
			endpoint += sep + "orderBy=-created&maxResults=100"
		case assistant.SourceKindGitLabProject:
			endpoint += sep + "sort=desc&per_page=100"
		}
	}
	r, err := connectorHTTPWithTimeout(ctx, h, s.Account, native.HTTPRequest{Method: http.MethodGet, URL: endpoint, Headers: map[string]string{"Accept": "application/json"}})
	if err != nil || r.StatusCode != 200 {
		return false
	}
	if s.Kind == assistant.SourceKindBitable {
		return bitableWriteObserved(s, req, r.Body)
	}
	if isTransition {
		var issue struct {
			Fields struct {
				Status  struct{ StatusCategory struct{ Key string } }
				Project struct{ Key string }
			}
		}
		return json.Unmarshal(r.Body, &issue) == nil && strings.EqualFold(issue.Fields.Project.Key, s.JiraProjectKey) && issue.Fields.Status.StatusCategory.Key == "done"
	}
	if req.Method != http.MethodPost {
		var issue struct{ State string }
		return json.Unmarshal(r.Body, &issue) == nil && (issue.State == "closed" || issue.State == "resolved")
	}
	// Each remaining endpoint lists comments for the original issue. Decode
	// strings so JSON escaping of HTML and Jira document nodes is immaterial.
	var comments any
	if json.Unmarshal(r.Body, &comments) != nil {
		return false
	}
	return containsReceiptMarker(comments, marker)
}

func containsReceiptMarker(value any, marker string) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, marker)
	case []any:
		for _, e := range v {
			if containsReceiptMarker(e, marker) {
				return true
			}
		}
	case map[string]any:
		for _, e := range v {
			if containsReceiptMarker(e, marker) {
				return true
			}
		}
	}
	return false
}
