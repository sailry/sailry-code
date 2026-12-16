package tasksnode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const wakeTopicSourceSyncBack = "source.sync_back"

type sourceSyncBackPayload struct {
	Project    string               `json:"project"`
	SourceRev  uint64               `json:"source_revision,omitempty"`
	SourceID   string               `json:"source_id"`
	Provider   string               `json:"provider"`
	EventKey   string               `json:"event_key"`
	EventKind  string               `json:"event_kind"`
	ItemID     uint64               `json:"item_id"`
	Title      string               `json:"title"`
	Summary    string               `json:"summary,omitempty"`
	Detail     string               `json:"detail,omitempty"`
	Delivery   string               `json:"delivery,omitempty"`
	ReviewNote string               `json:"review_note,omitempty"`
	Ref        protocol.ExternalRef `json:"ref"`
}

// sourceChannelAdapter handles built-in tracker sync. It never performs network
// HTTP on the board RPC path; it publishes a deduped "source.sync_back" wake
// event so Harness H1 executes it asynchronously with exponential retry.
type sourceChannelAdapter struct {
	provider string
	host     native.Host
	store    *assistant.Store
}

var _ native.ChannelAdapter = (*sourceChannelAdapter)(nil)

func newGitHubSourceAdapter(host native.Host, store *assistant.Store) native.ChannelAdapter {
	return &sourceChannelAdapter{provider: "github", host: host, store: store}
}

func newSentrySourceAdapter(host native.Host, store *assistant.Store) native.ChannelAdapter {
	return &sourceChannelAdapter{provider: "sentry", host: host, store: store}
}

func (a *sourceChannelAdapter) Provider() string { return a.provider }

func (a *sourceChannelAdapter) EmitTaskFeedback(ctx context.Context, ev protocol.TaskFeedbackEvent) error {
	if a == nil || a.host == nil || a.store == nil || (ev.Kind != protocol.TaskFeedbackAccepted && ev.Kind != protocol.TaskFeedbackDelivered) {
		return nil
	}
	for _, ref := range ev.ExternalRefs {
		if ref.Provider == a.provider {
			return a.publishPending(ctx, ev.Key)
		}
	}
	return nil
}

func (s *BoardService) restoreSourceWakes(ctx context.Context) error {
	return (&sourceChannelAdapter{host: s.host, store: s.store}).publishPending(ctx, "")
}

func (a *sourceChannelAdapter) publishPending(ctx context.Context, eventKey string) error {
	pending, err := a.store.PendingSourceWakes()
	if err != nil {
		return err
	}
	var joined error
	var finished []string
	for _, wake := range pending {
		if eventKey != "" && (wake.Event.Key != eventKey || wake.Provider != a.provider) {
			continue
		}
		adapter := sourceChannelAdapter{provider: wake.Provider, store: a.store, host: a.host}
		if err := adapter.emit(ctx, wake.Event, wake.SourceID, wake.Revision); err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		finished = append(finished, wake.ID)
	}
	return errors.Join(joined, a.store.FinishSourceWakes(finished...))
}

func (a *sourceChannelAdapter) emit(ctx context.Context, ev protocol.TaskFeedbackEvent, capturedID string, capturedRevision uint64) error {
	if a == nil || a.host == nil || a.store == nil {
		return nil
	}
	if ev.Kind != protocol.TaskFeedbackAccepted && ev.Kind != protocol.TaskFeedbackDelivered {
		return nil
	}
	if ev.Project == (protocol.ProjectID{}) || len(ev.ExternalRefs) == 0 {
		return nil
	}
	var matchingRefs []protocol.ExternalRef
	for _, ref := range ev.ExternalRefs {
		if strings.EqualFold(ref.Provider, a.provider) {
			matchingRefs = append(matchingRefs, ref)
		}
	}
	if len(matchingRefs) == 0 {
		return nil
	}
	var delivery, reviewNote string
	if ev.Item != 0 {
		if item, found, itemErr := a.store.Item(ev.Item); itemErr == nil && found && item.Revision >= ev.Revision {
			delivery = strings.TrimSpace(item.Delivery)
			reviewNote = strings.TrimSpace(item.ReviewNote)
		}
	}

	var accountByID map[protocol.ConnectorAccountID]native.ConnectorAccountSummary
	if a.provider == "sentry" {
		for _, ref := range matchingRefs {
			if org, proj, _, ok := parseSentryRefTarget(ref); ok && org == "" && proj == "" {
				if accounts, accErr := a.host.ListConnectorAccounts(ctx); accErr != nil {
					return accErr
				} else {
					accountByID = make(map[protocol.ConnectorAccountID]native.ConnectorAccountSummary, len(accounts))
					for _, acc := range accounts {
						accountByID[acc.ID] = acc
					}
				}
				break
			}
		}
	}

	var joined error
	for _, ref := range matchingRefs {
		sources, err := a.store.FeedbackSources(ev.Project, ev.Item, ref, ev.Kind)
		if err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		src, ok := matchEnabledSourceForRef(sources, a.provider, ref, accountByID)
		if !ok || capturedID != "" && (src.ID != capturedID || src.Revision != capturedRevision) {
			continue
		}
		if !twoWayActionNeeded(src, ref, ev.Kind) {
			continue
		}
		payload := sourceSyncBackPayload{
			Project:    ev.Project.String(),
			SourceID:   src.ID,
			SourceRev:  src.Revision,
			Provider:   a.provider,
			EventKey:   ev.Key,
			EventKind:  string(ev.Kind),
			ItemID:     ev.Item,
			Title:      ev.Title,
			Summary:    ev.Summary,
			Detail:     ev.Detail,
			Delivery:   assistant.TruncateUTF8Bytes(delivery, 2048),
			ReviewNote: assistant.TruncateUTF8Bytes(reviewNote, 1024),
			Ref:        ref,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		dedupeKey := ev.Key
		if len(ev.ExternalRefs) > 1 {
			dedupeKey = fmt.Sprintf("source:%x", sha256.Sum256([]byte(strings.Join([]string{ev.Key, a.provider, src.ID, ref.ID}, "\x00"))))
		}
		if _, err := a.host.PublishWake(ctx, wakeTopicSourceSyncBack, raw, dedupeKey); err != nil {
			joined = errors.Join(joined, err)
		}
	}
	return joined
}

func parseGitHubRefTarget(ref protocol.ExternalRef) (owner, repo string, number int, ok bool) {
	if !strings.EqualFold(ref.Provider, "github") || (ref.Kind != "issue" && ref.Kind != "pull_request") {
		return "", "", 0, false
	}
	repoPart, numStr, found := strings.Cut(strings.TrimSpace(ref.ID), "#")
	if !found || repoPart == "" || numStr == "" {
		return "", "", 0, false
	}
	owner, repo, found = strings.Cut(repoPart, "/")
	if !found || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	return owner, repo, n, true
}

func parseSentryRefTarget(ref protocol.ExternalRef) (org, project, issueID string, ok bool) {
	if !strings.EqualFold(ref.Provider, "sentry") || ref.Kind != "issue" {
		return "", "", "", false
	}
	parts := strings.Split(strings.TrimSpace(ref.ID), "/")
	if len(parts) == 3 && parts[0] != "" && parts[1] != "" && parts[2] != "" {
		org, project, issueID = parts[0], parts[1], parts[2]
		if !allDigits(issueID) {
			fromURL := sentryIssueIDFromURL(ref.URL)
			if fromURL == "" {
				return "", "", "", false
			}
			issueID = fromURL
		}
		return org, project, issueID, true
	}
	if fromURL := sentryIssueIDFromURL(ref.URL); fromURL != "" {
		return "", "", fromURL, true
	}
	return "", "", "", false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func sentryIssueIDFromURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	segs := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i := 0; i < len(segs)-1; i++ {
		if segs[i] == "issues" && allDigits(segs[i+1]) {
			return segs[i+1]
		}
	}
	return ""
}

func sentryURLMatchesSource(rawURL string, src assistant.ProjectSource, accountByID map[protocol.ConnectorAccountID]native.ConnectorAccountSummary) bool {
	acct, ok := accountByID[src.Account]
	if !ok {
		return false
	}
	base, err := connectorAPIBase(acct, assistant.SourceKindSentryProject)
	if err != nil {
		return false
	}
	parsedBase, err := url.Parse(base)
	if err != nil || parsedBase.Hostname() == "" {
		return false
	}
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || !strings.EqualFold(parsedURL.Hostname(), parsedBase.Hostname()) {
		return false
	}
	segs := strings.Split(strings.Trim(parsedURL.Path, "/"), "/")
	for i := 0; i < len(segs)-1; i++ {
		if segs[i] == "organizations" && segs[i+1] != "" {
			return strings.EqualFold(segs[i+1], src.SentryOrg)
		}
	}
	return true
}

func matchEnabledSourceForRef(sources []assistant.ProjectSource, provider string, ref protocol.ExternalRef, accountByID map[protocol.ConnectorAccountID]native.ConnectorAccountSummary) (assistant.ProjectSource, bool) {
	switch provider {
	case "github":
		owner, repo, _, ok := parseGitHubRefTarget(ref)
		if !ok {
			return assistant.ProjectSource{}, false
		}
		for _, src := range sources {
			if src.Enabled && src.Kind == assistant.SourceKindGitHubRepo &&
				strings.EqualFold(src.Owner, owner) && strings.EqualFold(src.Repo, repo) {
				return src, true
			}
		}
	case "sentry":
		org, proj, _, ok := parseSentryRefTarget(ref)
		if !ok {
			return assistant.ProjectSource{}, false
		}
		for _, src := range sources {
			if !src.Enabled || src.Kind != assistant.SourceKindSentryProject {
				continue
			}
			if org == "" && proj == "" {
				if sentryURLMatchesSource(ref.URL, src, accountByID) {
					return src, true
				}
				continue
			}
			if strings.EqualFold(src.SentryOrg, org) && strings.EqualFold(src.SentryProject, proj) {
				return src, true
			}
		}
	default:
		for _, src := range sources {
			if src.Enabled && src.Kind.Provider() == provider && ref.Provider == provider {
				if _, ok := engineeringIssueID(src, ref); ok {
					return src, true
				}
			}
		}
	}
	return assistant.ProjectSource{}, false
}

func twoWayActionNeeded(src assistant.ProjectSource, ref protocol.ExternalRef, kind protocol.TaskFeedbackKind) bool {
	if !src.Enabled {
		return false
	}
	switch src.Kind {
	case assistant.SourceKindGitHubRepo:
		if ref.Kind != "issue" && ref.Kind != "pull_request" {
			return false
		}
		switch kind {
		case protocol.TaskFeedbackAccepted:
			return src.TwoWay.CommentOnDone || (src.TwoWay.CloseIssueOnDone && ref.Kind == "issue")
		case protocol.TaskFeedbackDelivered:
			return src.TwoWay.CommentOnDelivered
		}
	case assistant.SourceKindTencentDocs, assistant.SourceKindDingTable, assistant.SourceKindWeComTable, assistant.SourceKindBitable, assistant.SourceKindSentryProject, assistant.SourceKindGiteeRepo, assistant.SourceKindGiteaRepo, assistant.SourceKindGitLabProject, assistant.SourceKindBitbucketRepo, assistant.SourceKindLinearTeam, assistant.SourceKindJiraProject:
		if ref.Kind != "issue" {
			return false
		}
		return kind == protocol.TaskFeedbackAccepted && (src.TwoWay.CloseIssueOnDone || src.TwoWay.CommentOnDone) || kind == protocol.TaskFeedbackDelivered && src.TwoWay.CommentOnDelivered
	}
	return false
}

func formatGitHubSyncComment(p sourceSyncBackPayload) string {
	var b strings.Builder
	title := compactLine(p.Title, 200)
	if title == "" {
		title = "Task update"
	}
	if p.EventKind == string(protocol.TaskFeedbackDelivered) {
		if p.ItemID > 0 {
			fmt.Fprintf(&b, "Delivered for review in Sailry (#T-%d): %s", p.ItemID, title)
		} else {
			fmt.Fprintf(&b, "Delivered for review in Sailry: %s", title)
		}
	} else {
		if p.ItemID > 0 {
			fmt.Fprintf(&b, "Completed in Sailry (#T-%d): %s", p.ItemID, title)
		} else {
			fmt.Fprintf(&b, "Completed in Sailry: %s", title)
		}
	}
	if delivery := strings.TrimSpace(p.Delivery); delivery != "" {
		b.WriteString("\n\nDelivery:\n")
		b.WriteString(assistant.TruncateUTF8Bytes(delivery, 1800))
	}
	note := strings.TrimSpace(p.ReviewNote)
	if note == "" && strings.TrimSpace(p.Detail) != "" && strings.TrimSpace(p.Detail) != strings.TrimSpace(p.Delivery) {
		note = strings.TrimSpace(p.Detail)
	}
	if note != "" {
		b.WriteString("\n\nNote:\n")
		b.WriteString(assistant.TruncateUTF8Bytes(note, 1000))
	}
	return assistant.TruncateUTF8Bytes(strings.TrimSpace(b.String()), 4000)
}

func isRetryableConnectorHTTP(statusCode int, headers http.Header, err error) bool {
	if err != nil {
		if faultIs(err, protocol.ErrorCodeUnavailable) || faultIs(err, protocol.ErrorCodeCancelled) {
			return true
		}
		var fault *protocol.Fault
		if errors.As(err, &fault) {
			return false
		}
		return true
	}
	if statusCode == http.StatusTooManyRequests || statusCode >= 500 {
		return true
	}
	if statusCode == http.StatusForbidden && headerEqualsTrimmed(headers, "X-RateLimit-Remaining", "0") {
		return true
	}
	return false
}

func headerEqualsTrimmed(headers http.Header, name, want string) bool {
	if headers == nil {
		return false
	}
	if strings.TrimSpace(headers.Get(name)) == want {
		return true
	}
	for k, vals := range headers {
		if strings.EqualFold(k, name) {
			for _, v := range vals {
				if strings.TrimSpace(v) == want {
					return true
				}
			}
		}
	}
	return false
}

type syncStep struct {
	legacy string
	id     string
	target string
}

func sourceSyncStepKey(eventKey, sourceID, refID, step string) syncStep {
	raw, _ := json.Marshal([]string{eventKey, sourceID, refID, step})
	return syncStep{
		legacy: assistant.TruncateUTF8Bytes(strings.Join([]string{eventKey, sourceID, refID, step}, ":"), 256),
		id:     fmt.Sprintf("%x", sha256.Sum256(raw)),
		target: refID,
	}
}

// Read the original target after an ambiguous result. Absence of a matching
// receipt is inconclusive: a request can still be completing on the provider.
func observedSync(ctx context.Context, host native.Host, src assistant.ProjectSource, req native.HTTPRequest, marker string) bool {
	get := func(endpoint string, out any) bool {
		resp, err := connectorHTTPWithTimeout(ctx, host, src.Account, native.HTTPRequest{Method: http.MethodGet, URL: endpoint, Headers: map[string]string{"Accept": "application/json"}})
		return err == nil && resp.StatusCode == http.StatusOK && json.Unmarshal(resp.Body, out) == nil
	}
	if src.Kind != assistant.SourceKindGitHubRepo && src.Kind != assistant.SourceKindSentryProject {
		return observeEngineeringWrite(ctx, host, src, req, marker)
	}
	switch req.Method {
	case http.MethodPost:
		var comments []struct {
			Body string `json:"body"`
			Data struct {
				Text string `json:"text"`
			} `json:"data"`
		}
		endpoint := req.URL
		if src.Kind == assistant.SourceKindGitHubRepo {
			endpoint += "?per_page=100"
		}
		for page := 1; ctx.Err() == nil; page++ {
			if !get(endpoint, &comments) {
				return false
			}
			for _, c := range comments {
				if strings.Contains(c.Body, marker) || strings.Contains(c.Data.Text, marker) {
					return true
				}
			}
			if src.Kind != assistant.SourceKindGitHubRepo || len(comments) < 100 {
				return false
			}
			endpoint = fmt.Sprintf("%s?per_page=100&page=%d", req.URL, page+1)
		}
	case http.MethodPatch:
		var issue struct {
			State string `json:"state"`
		}
		return get(req.URL, &issue) && issue.State == "closed"
	case http.MethodPut:
		u, err := url.Parse(req.URL)
		if err != nil {
			return false
		}
		id := u.Query().Get("id")
		if !allDigits(id) {
			return false
		}
		u.Path = "/api/0/organizations/" + src.SentryOrg + "/issues/" + id + "/"
		u.RawQuery = ""
		var issue struct {
			Status  string `json:"status"`
			Details struct {
				Next bool `json:"inNextRelease"`
			} `json:"statusDetails"`
			Project struct {
				Slug string `json:"slug"`
			} `json:"project"`
		}
		return get(u.String(), &issue) && issue.Project.Slug == src.SentryProject && (issue.Status == "resolved" || issue.Details.Next)
	}
	return false
}
func runSyncHTTP(
	ctx context.Context,
	host native.Host,
	store *assistant.Store,
	src assistant.ProjectSource,
	step syncStep, errLabel string,
	req native.HTTPRequest,
) (retryErr error, stop bool) {
	if done, err := store.HasWakeHandled(step.legacy, wakeHandledKindSourceSync); err != nil {
		return err, true
	} else if done {
		return nil, false
	}
	target := errLabel + " (" + step.target + ")"
	marker := "<!-- sailry-work:" + step.id + " -->"
	if req.Method == http.MethodPost && (src.Kind == assistant.SourceKindGitHubRepo || src.Kind == assistant.SourceKindSentryProject) {
		var body map[string]string
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return err, true
		}
		field := "body"
		if src.Kind == assistant.SourceKindSentryProject {
			field = "text"
		}
		body[field] += "\n\n" + marker
		req.Body, _ = json.Marshal(body)
	}
	state, err := store.ReserveSync(step.id)
	if err != nil {
		return err, true
	}
	switch state {
	case "succeeded":
		return nil, false
	case "reserved", "unknown":
		if observedSync(ctx, host, src, req, marker) {
			err := store.FinishSync(src, step.id, "succeeded", target)
			return err, err != nil
		}
		return store.FinishSync(src, step.id, "unknown", target), true
	case "failed":
		return nil, true
	}
	resp, err := connectorHTTPWithTimeout(ctx, host, src.Account, req)
	if err != nil {
		return errors.Join(fmt.Errorf("%s requires remote inspection", errLabel), store.FinishSync(src, step.id, "unknown", target)), true
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := fmt.Errorf("%s returned HTTP %d", errLabel, resp.StatusCode)
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout {
			return errors.Join(apiErr, store.FinishSync(src, step.id, "unknown", target)), true
		}
		recordSyncError(store, src, apiErr)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden && headerEqualsTrimmed(resp.Headers, "X-RateLimit-Remaining", "0") {
			if err := store.FinishSync(src, step.id, "retry", target); err != nil {
				return err, true
			}
			return apiErr, true
		}
		return store.FinishSync(src, step.id, "failed", target), true
	}
	if src.Kind.TableSource() && src.Kind != assistant.SourceKindBitable {
		if outcome := tableReceipt(src, req, resp.Body); outcome != "succeeded" {
			err := errors.New("table update requires remote inspection")
			if outcome == "failed" {
				err = errors.New("table write-back failed, check the result column and permissions")
				recordSyncError(store, src, err)
			}
			return errors.Join(err, store.FinishSync(src, step.id, outcome, target)), true
		}
	}
	if src.Kind == assistant.SourceKindBitable {
		var result struct {
			Code *int `json:"code"`
		}
		if json.Unmarshal(resp.Body, &result) != nil || result.Code == nil {
			return errors.Join(errors.New("Bitable update requires remote inspection"), store.FinishSync(src, step.id, "unknown", target)), true
		}
		if *result.Code != 0 {
			err := errors.New("Bitable write-back failed, check the text column and table permissions")
			recordSyncError(store, src, err)
			return errors.Join(err, store.FinishSync(src, step.id, "failed", target)), true
		}
	}
	if src.Kind == assistant.SourceKindLinearTeam && !linearMutationOK(resp.Body) {
		return errors.Join(errors.New("Linear mutation requires remote inspection"), store.FinishSync(src, step.id, "unknown", target)), true
	}
	if err := store.FinishSync(src, step.id, "succeeded", target); err != nil {
		return err, true
	}
	return nil, false
}

func handleSourceSyncBack(ctx context.Context, host native.Host, event native.WakeEvent) error {
	if host == nil {
		return nil
	}
	var payload sourceSyncBackPayload
	if len(bytes.TrimSpace(event.Payload)) == 0 || json.Unmarshal(event.Payload, &payload) != nil {
		return nil
	}
	projectID, err := protocol.ParseProjectID(strings.TrimSpace(payload.Project))
	if err != nil || projectID == (protocol.ProjectID{}) || strings.TrimSpace(payload.SourceID) == "" {
		return nil
	}
	if err := payload.Ref.Validate(); err != nil {
		return nil
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return errors.New("Work service is unavailable for source delivery")
	}
	if !hasProjectAccess(ctx, host, projectID) {
		return nil
	}
	kind := protocol.TaskFeedbackKind(payload.EventKind)
	candidates, err := svc.store.FeedbackSources(projectID, payload.ItemID, payload.Ref, kind)
	if err != nil {
		return err
	}
	var src assistant.ProjectSource
	for _, candidate := range candidates {
		if candidate.ID == payload.SourceID && candidate.Kind.Provider() == payload.Ref.Provider {
			src = candidate
			break
		}
	}
	if !src.Enabled || payload.SourceRev != 0 && payload.SourceRev != src.Revision {
		return nil
	}
	if src.Project != projectID && (payload.SourceRev == 0 || src.Project != (protocol.ProjectID{}) && !hasProjectAccess(ctx, host, src.Project)) {
		return nil
	}
	if !twoWayActionNeeded(src, payload.Ref, kind) {
		return nil
	}

	accounts, err := host.ListConnectorAccounts(ctx)
	if err != nil {
		recordSyncError(svc.store, src, err)
		if isRetryableConnectorHTTP(0, nil, err) {
			return err
		}
		return nil
	}
	var account native.ConnectorAccountSummary
	var hasAccount bool
	for _, a := range accounts {
		if a.ID == src.Account {
			account, hasAccount = a, true
			break
		}
	}
	if !hasAccount || !account.Enabled || !connectorAccountMatchesSource(account, src.Kind) {
		recordSyncError(svc.store, src, errors.New("connector account is unavailable for two-way sync"))
		return nil
	}
	base, err := connectorAPIBase(account, src.Kind)
	if err != nil {
		recordSyncError(svc.store, src, err)
		return nil
	}

	switch src.Kind {
	case assistant.SourceKindGitHubRepo:
		owner, repo, number, ok := parseGitHubRefTarget(payload.Ref)
		if !ok || !strings.EqualFold(owner, src.Owner) || !strings.EqualFold(repo, src.Repo) {
			return nil
		}
		headers := map[string]string{
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": "2022-11-28",
			"Content-Type":         "application/json",
		}
		wantComment := (kind == protocol.TaskFeedbackAccepted && src.TwoWay.CommentOnDone) ||
			(kind == protocol.TaskFeedbackDelivered && src.TwoWay.CommentOnDelivered)
		wantClose := kind == protocol.TaskFeedbackAccepted && src.TwoWay.CloseIssueOnDone && payload.Ref.Kind == "issue"

		if wantComment {
			commentStepKey := sourceSyncStepKey(payload.EventKey, src.ID, payload.Ref.ID, "comment")
			body, err := json.Marshal(struct {
				Body string `json:"body"`
			}{Body: formatGitHubSyncComment(payload)})
			if err != nil {
				return nil
			}
			endpoint := fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments",
				base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), number)
			if retryErr, stop := runSyncHTTP(ctx, host, svc.store, src, commentStepKey, "GitHub comment", native.HTTPRequest{
				Method:  http.MethodPost,
				URL:     endpoint,
				Headers: headers,
				Body:    body,
			}); stop {
				return retryErr
			}
		}

		if wantClose {
			closeStepKey := sourceSyncStepKey(payload.EventKey, src.ID, payload.Ref.ID, "close")
			endpoint := fmt.Sprintf("%s/repos/%s/%s/issues/%d",
				base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), number)
			if retryErr, stop := runSyncHTTP(ctx, host, svc.store, src, closeStepKey, "GitHub issue close", native.HTTPRequest{
				Method:  http.MethodPatch,
				URL:     endpoint,
				Headers: headers,
				Body:    []byte(`{"state":"closed"}`),
			}); stop {
				return retryErr
			}
		}

	case assistant.SourceKindSentryProject:
		org, proj, issueID, ok := parseSentryRefTarget(payload.Ref)
		if !ok || issueID == "" {
			return nil
		}
		if org == "" && proj == "" {
			if !sentryURLMatchesSource(payload.Ref.URL, src, map[protocol.ConnectorAccountID]native.ConnectorAccountSummary{account.ID: account}) {
				return nil
			}
		}
		if org != "" && !strings.EqualFold(org, src.SentryOrg) {
			return nil
		}
		if proj != "" && !strings.EqualFold(proj, src.SentryProject) {
			return nil
		}
		headers := map[string]string{"Accept": "application/json", "Content-Type": "application/json"}
		comment := (kind == protocol.TaskFeedbackAccepted && src.TwoWay.CommentOnDone) || (kind == protocol.TaskFeedbackDelivered && src.TwoWay.CommentOnDelivered)
		if comment {
			issueURL := fmt.Sprintf("%s/api/0/organizations/%s/issues/%s/", base, url.PathEscape(src.SentryOrg), url.PathEscape(issueID))
			var target struct {
				ID      string `json:"id"`
				Project struct {
					Slug string `json:"slug"`
				} `json:"project"`
			}
			res, err := connectorHTTPWithTimeout(ctx, host, src.Account, native.HTTPRequest{Method: http.MethodGet, URL: issueURL, Headers: headers})
			if err != nil {
				return err
			}
			if res.StatusCode != http.StatusOK {
				recordSyncError(svc.store, src, fmt.Errorf("Sentry issue lookup returned HTTP %d", res.StatusCode))
				if isRetryableConnectorHTTP(res.StatusCode, res.Headers, nil) {
					return fmt.Errorf("Sentry issue lookup unavailable")
				}
				return nil
			}
			if json.Unmarshal(res.Body, &target) != nil || target.ID != issueID || target.Project.Slug != src.SentryProject {
				recordSyncError(svc.store, src, errors.New("Sentry issue does not belong to the bound project"))
				return nil
			}
			body, _ := json.Marshal(map[string]string{"text": formatGitHubSyncComment(payload)})
			noteURL := fmt.Sprintf("%s/api/0/organizations/%s/issues/%s/comments/", base, url.PathEscape(src.SentryOrg), url.PathEscape(issueID))
			if err, stop := runSyncHTTP(ctx, host, svc.store, src, sourceSyncStepKey(payload.EventKey, src.ID, payload.Ref.ID, "note"), "Sentry issue note", native.HTTPRequest{Method: http.MethodPost, URL: noteURL, Headers: headers, Body: body}); stop {
				return err
			}
		}
		if kind == protocol.TaskFeedbackAccepted && src.TwoWay.CloseIssueOnDone {
			endpoint := fmt.Sprintf("%s/api/0/projects/%s/%s/issues/?id=%s", base, url.PathEscape(src.SentryOrg), url.PathEscape(src.SentryProject), url.QueryEscape(issueID))
			if err, stop := runSyncHTTP(ctx, host, svc.store, src, sourceSyncStepKey(payload.EventKey, src.ID, payload.Ref.ID, "resolve"), "Sentry resolution in next release", native.HTTPRequest{Method: http.MethodPut, URL: endpoint, Headers: headers, Body: []byte(`{"status":"resolvedInNextRelease"}`)}); stop {
				return err
			}
		}
	default:
		if err := writeEngineeringFeedback(ctx, host, svc.store, src, base, payload, kind); err != nil {
			return err
		}
	}

	if src.Cursor.LastError != "" {
		_, _ = svc.store.SetProjectSourceError(src.Project, src.ID, "")
	}
	return nil
}

func recordSyncError(store *assistant.Store, src assistant.ProjectSource, err error) {
	if store == nil || err == nil {
		return
	}
	_, _ = store.SetProjectSourceError(src.Project, src.ID, sanitizeExternalError(err))
}
