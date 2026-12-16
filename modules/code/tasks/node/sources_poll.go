package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	sourceRequestTimeout = 8 * time.Second
	sourcePollMaxBudget  = 25 * time.Second
	sourcePollWorkers    = 4
	githubMaxIssuePages  = 3
)

func connectorHTTPWithTimeout(ctx context.Context, host native.Host, account protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, sourceRequestTimeout)
	defer cancel()
	return host.ConnectorHTTP(reqCtx, account, req)
}

func validSourcePathSegment(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\?#%\x00") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

type pollSourcesResult struct {
	Polled       int
	NewOrChanged []assistant.TriageItem
	Errors       map[string]string
}

func connectorAccountMatchesSource(account native.ConnectorAccountSummary, kind assistant.SourceKind) bool {
	if kind == assistant.SourceKindRSSFeed {
		return true
	}
	want := kind.ConnectorKind()
	if want == "" {
		return false
	}
	return strings.EqualFold(string(account.Kind), string(want))
}

func isGitHubCopilotHost(host string) bool {
	lower := strings.ToLower(strings.TrimSpace(host))
	return lower == "api.githubcopilot.com" || strings.HasSuffix(lower, ".githubcopilot.com")
}

func connectorAPIBase(account native.ConnectorAccountSummary, kind assistant.SourceKind) (string, error) {
	if account.BaseURL != "" {
		useBase := true
		if kind == assistant.SourceKindGitHubRepo {
			if parsed, err := url.Parse(account.BaseURL); err == nil && isGitHubCopilotHost(parsed.Hostname()) {
				useBase = false
			}
		}
		if useBase {
			return strings.TrimRight(account.BaseURL, "/"), nil
		}
	}
	host := ""
	if len(account.AllowedHosts) > 0 {
		host = strings.TrimSpace(account.AllowedHosts[0])
	}
	switch kind {
	case assistant.SourceKindGitHubRepo:
		host = ""
		for _, candidate := range account.AllowedHosts {
			h := strings.TrimSpace(candidate)
			if strings.EqualFold(h, "api.github.com") {
				host = h
				break
			}
			if host == "" && h != "" && !isGitHubCopilotHost(h) {
				host = h
			}
		}
		if host == "" {
			host = "api.github.com"
		}
		lower := strings.ToLower(host)
		if lower == "api.github.com" || strings.HasPrefix(lower, "api.") {
			return "https://" + host, nil
		}
		return "https://" + host + "/api/v3", nil
	case assistant.SourceKindSentryProject:
		if host == "" {
			host = "sentry.io"
		}
		return "https://" + host, nil
	case assistant.SourceKindGiteeRepo:
		if host == "" {
			host = "gitee.com"
		}
		return "https://" + host + "/api/v5", nil
	case assistant.SourceKindBitbucketRepo:
		if host == "" {
			host = "api.bitbucket.org"
		}
		return "https://" + host + "/2.0", nil
	case assistant.SourceKindGitLabProject:
		if host == "" {
			host = "gitlab.com"
		}
		return "https://" + host, nil
	case assistant.SourceKindLinearTeam:
		if host == "" {
			host = "api.linear.app"
		}
		return "https://" + host + "/graphql", nil
	case assistant.SourceKindGiteaRepo, assistant.SourceKindJiraProject:
		if host != "" {
			return "https://" + host, nil
		}
		return "", errors.New("connector API base is required")
	default:
		return "", errors.New("unsupported external source kind")
	}
}

func sanitizeExternalError(err error) string {
	if err == nil {
		return ""
	}
	var fault *protocol.Fault
	var msg string
	if errors.As(err, &fault) && fault != nil {
		msg = fault.Message
	} else {
		msg = err.Error()
	}
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, msg)
	clean = strings.Join(strings.Fields(clean), " ")
	// Defensively redact anything resembling a bearer/token credential.
	for _, marker := range []string{"Bearer ", "bearer ", "token ", "Token ", "ghp_", "gho_", "github_pat_", "glpat-", "lin_api_", "ATATT3", "ATBB", "access_token=", "sntrys_", "sntryu_"} {
		if idx := strings.Index(clean, marker); idx >= 0 {
			clean = strings.TrimSpace(clean[:idx]) + " [redacted]"
		}
	}
	if clean == "" {
		clean = "external source request failed"
	}
	return assistant.TruncateUTF8Bytes(clean, 512)
}

func safeHTTPURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return raw
}

func parseRFC3339Millis(raw string, fallback int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UnixMilli()
		}
	}
	return fallback
}

func newerTimestampString(current, candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return current
	}
	if current == "" {
		return candidate
	}
	curMs := parseRFC3339Millis(current, 0)
	candMs := parseRFC3339Millis(candidate, 0)
	if candMs > curMs {
		return candidate
	}
	return current
}

func extractAPIMessage(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	msg := strings.TrimSpace(payload.Message)
	if msg == "" {
		msg = strings.TrimSpace(payload.Detail)
	}
	if msg == "" {
		return ""
	}
	return assistant.TruncateUTF8Bytes(sanitizeExternalError(errors.New(msg)), 160)
}

type ghIssuePayload struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	State     string `json:"state"`
	HTMLURL   string `json:"html_url"`
	UpdatedAt string `json:"updated_at"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *struct {
		URL     string `json:"url"`
		HTMLURL string `json:"html_url"`
	} `json:"pull_request"`
}

type ghActionsRunsPayload struct {
	WorkflowRuns []struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		DisplayTitle string `json:"display_title"`
		HeadBranch   string `json:"head_branch"`
		HeadSHA      string `json:"head_sha"`
		Status       string `json:"status"`
		Conclusion   string `json:"conclusion"`
		HTMLURL      string `json:"html_url"`
		UpdatedAt    string `json:"updated_at"`
		Actor        *struct {
			Login string `json:"login"`
		} `json:"actor"`
	} `json:"workflow_runs"`
}

type sentryIssuePayload struct {
	ID          string `json:"id"`
	ShortID     string `json:"shortId"`
	Title       string `json:"title"`
	Culprit     string `json:"culprit"`
	Permalink   string `json:"permalink"`
	Status      string `json:"status"`
	Substatus   string `json:"substatus"`
	Level       string `json:"level"`
	Priority    string `json:"priority"`
	Platform    string `json:"platform"`
	Logger      string `json:"logger"`
	IssueType   string `json:"issueType"`
	Count       string `json:"count"`
	UserCount   int    `json:"userCount"`
	FirstSeen   string `json:"firstSeen"`
	LastSeen    string `json:"lastSeen"`
	IsUnhandled bool   `json:"isUnhandled"`
	AssignedTo  *struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"assignedTo"`
	Metadata *struct {
		Type     string `json:"type"`
		Value    string `json:"value"`
		Title    string `json:"title"`
		Filename string `json:"filename"`
		Function string `json:"function"`
	} `json:"metadata"`
}

func formatSentryTimestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format("2006-01-02 15:04 UTC")
		}
	}
	return ""
}

func pollGitHubSource(
	ctx context.Context,
	host native.Host,
	account native.ConnectorAccountSummary,
	src assistant.ProjectSource,
	now time.Time,
) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	base, err := connectorAPIBase(account, assistant.SourceKindGitHubRepo)
	if err != nil {
		return nil, src.Cursor, err
	}
	nowMs := now.UnixMilli()
	nextCursor := src.Cursor
	var drafts []assistant.TriageItem
	var partialErrs []error

	if src.IncludeIssues || src.IncludePRs {
		q := url.Values{}
		q.Set("state", "open")
		q.Set("sort", "updated")
		if src.Cursor.UpdatedSince != "" {
			q.Set("direction", "asc")
			q.Set("since", src.Cursor.UpdatedSince)
		} else {
			q.Set("direction", "desc")
		}
		q.Set("per_page", "50")
		if len(src.Labels) > 0 {
			q.Set("labels", strings.Join(src.Labels, ","))
		}
		nextURL := fmt.Sprintf("%s/repos/%s/%s/issues?%s",
			base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), q.Encode())
		headers := conditionalHeaders(src.Cursor.ETag, src.Cursor.LastModified, "application/vnd.github+json")
		headers["X-GitHub-Api-Version"] = "2022-11-28"
		req := native.HTTPRequest{Method: http.MethodGet, URL: nextURL, Headers: headers}
		err := readSourcePages(ctx, host, src, req, githubMaxIssuePages, &nextCursor.ETag, &nextCursor.LastModified, &nextCursor.Page, func(body []byte) error {
			var issues []ghIssuePayload
			if err := json.Unmarshal(body, &issues); err != nil {
				return errors.New("invalid GitHub issues response")
			}
			for _, issue := range issues {
				if issue.Number <= 0 {
					continue
				}
				nextCursor.UpdatedSince = newerTimestampString(nextCursor.UpdatedSince, issue.UpdatedAt)
				isPR := issue.PullRequest != nil
				if isPR && !src.IncludePRs {
					continue
				}
				if !isPR && !src.IncludeIssues {
					continue
				}
				kind := "issue"
				key := fmt.Sprintf("#%d", issue.Number)
				if isPR {
					kind = "pull_request"
					key = fmt.Sprintf("PR #%d", issue.Number)
				}
				rev := strings.TrimSpace(issue.UpdatedAt)
				urlStr := safeHTTPURL(issue.HTMLURL)
				if urlStr == "" && issue.PullRequest != nil {
					urlStr = safeHTTPURL(issue.PullRequest.HTMLURL)
				}
				updatedMs := parseRFC3339Millis(issue.UpdatedAt, nowMs)
				ref := protocol.ExternalRef{
					Provider:  "github",
					Kind:      kind,
					ID:        fmt.Sprintf("%s/%s#%d", src.Owner, src.Repo, issue.Number),
					Key:       key,
					URL:       urlStr,
					Revision:  assistant.TruncateUTF8Bytes(rev, 128),
					UpdatedAt: updatedMs,
				}
				var author string
				if issue.User != nil {
					author = strings.TrimSpace(issue.User.Login)
				}
				labels := make([]string, 0, len(issue.Labels))
				for _, lbl := range issue.Labels {
					if name := strings.TrimSpace(lbl.Name); name != "" {
						labels = append(labels, name)
					}
				}
				drafts = append(drafts, assistant.TriageItem{
					Ref:       ref,
					Title:     issue.Title,
					Summary:   issue.Body,
					Author:    author,
					Labels:    labels,
					UpdatedAt: updatedMs,
				})
			}
			return nil
		})
		if err != nil {
			partialErrs = append(partialErrs, err)
		}
	}

	if src.IncludeCI {
		q := url.Values{}
		q.Set("status", "failure")
		q.Set("per_page", "20")
		if src.Branch != "" {
			q.Set("branch", src.Branch)
		}
		endpoint := fmt.Sprintf("%s/repos/%s/%s/actions/runs?%s",
			base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), q.Encode())
		headers := conditionalHeaders(src.Cursor.ActionsETag, src.Cursor.ActionsLastModified, "application/vnd.github+json")
		headers["X-GitHub-Api-Version"] = "2022-11-28"
		req := native.HTTPRequest{Method: http.MethodGet, URL: endpoint, Headers: headers}
		err := readSourcePages(ctx, host, src, req, githubMaxIssuePages, &nextCursor.ActionsETag, &nextCursor.ActionsLastModified, &nextCursor.ActionsPage, func(body []byte) error {
			var runs ghActionsRunsPayload
			if err := json.Unmarshal(body, &runs); err != nil {
				return errors.New("invalid GitHub Actions response")
			}
			for _, run := range runs.WorkflowRuns {
				if run.ID <= 0 {
					continue
				}
				sha := strings.TrimSpace(run.HeadSHA)
				workflow := strings.TrimSpace(run.Name)
				if workflow == "" {
					workflow = "CI"
				}
				branch := strings.TrimSpace(run.HeadBranch)
				if branch == "" {
					branch = strings.TrimSpace(src.Branch)
				}
				if branch == "" {
					branch = "default"
				}
				key := assistant.TruncateUTF8Bytes(strings.TrimSpace(workflow+"/"+branch), 128)
				updatedMs := parseRFC3339Millis(run.UpdatedAt, nowMs)
				rev := sha
				if rev == "" {
					rev = strings.TrimSpace(run.UpdatedAt)
				}
				ref := protocol.ExternalRef{
					Provider:  "github",
					Kind:      "ci_run",
					ID:        fmt.Sprintf("%s/%s@%d", src.Owner, src.Repo, run.ID),
					Key:       key,
					URL:       safeHTTPURL(run.HTMLURL),
					Revision:  assistant.TruncateUTF8Bytes(rev, 128),
					UpdatedAt: updatedMs,
				}
				title := fmt.Sprintf("CI failed: %s on %s", workflow, branch)
				if dt := strings.TrimSpace(run.DisplayTitle); dt != "" {
					title = fmt.Sprintf("CI failed: %s (%s)", workflow, dt)
				}
				ciState := strings.TrimSpace(run.Conclusion)
				if ciState == "" {
					ciState = strings.TrimSpace(run.Status)
				}
				if ciState == "" {
					ciState = "failure"
				}
				var author string
				if run.Actor != nil {
					author = strings.TrimSpace(run.Actor.Login)
				}
				var summaryParts []string
				summaryParts = append(summaryParts, "workflow="+workflow, "branch="+branch)
				if sha != "" {
					shortSHA := sha
					if len(shortSHA) > 12 {
						shortSHA = shortSHA[:12]
					}
					summaryParts = append(summaryParts, "sha="+shortSHA)
				}
				drafts = append(drafts, assistant.TriageItem{
					Ref:       ref,
					Title:     title,
					Summary:   strings.Join(summaryParts, " · "),
					Author:    author,
					CIState:   ciState,
					UpdatedAt: updatedMs,
				})
			}

			return nil
		})
		if err != nil {
			partialErrs = append(partialErrs, err)
		}
	}
	return drafts, nextCursor, errors.Join(partialErrs...)
}

func pollSentrySource(
	ctx context.Context,
	host native.Host,
	account native.ConnectorAccountSummary,
	src assistant.ProjectSource,
	now time.Time,
) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	base, err := connectorAPIBase(account, assistant.SourceKindSentryProject)
	if err != nil {
		return nil, src.Cursor, err
	}
	nowMs := now.UnixMilli()
	nextCursor := src.Cursor

	query := strings.TrimSpace(src.SentryQuery)
	if query == "" {
		query = "is:unresolved"
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("limit", "50")
	endpoint := fmt.Sprintf("%s/api/0/projects/%s/%s/issues/?%s",
		base, url.PathEscape(src.SentryOrg), url.PathEscape(src.SentryProject), q.Encode())
	req := native.HTTPRequest{Method: http.MethodGet, URL: endpoint, Headers: conditionalHeaders(src.Cursor.ETag, src.Cursor.LastModified, "application/json")}
	var drafts []assistant.TriageItem
	err = readSourcePages(ctx, host, src, req, 5, &nextCursor.ETag, &nextCursor.LastModified, &nextCursor.Page, func(body []byte) error {
		var issues []sentryIssuePayload
		if err := json.Unmarshal(body, &issues); err != nil {
			return errors.New("invalid Sentry issues response")
		}
		for _, issue := range issues {
			rawID := strings.TrimSpace(issue.ID)
			if rawID != "" && !validSourcePathSegment(rawID) {
				continue
			}
			shortID := strings.TrimSpace(issue.ShortID)
			if shortID != "" && !validSourcePathSegment(shortID) {
				continue
			}
			idTail := rawID
			if idTail == "" {
				idTail = shortID
			}
			if idTail == "" {
				continue
			}
			key := shortID
			if key == "" {
				key = rawID
			}
			nextCursor.UpdatedSince = newerTimestampString(nextCursor.UpdatedSince, issue.LastSeen)
			updatedMs := parseRFC3339Millis(issue.LastSeen, nowMs)
			urlStr := safeHTTPURL(issue.Permalink)
			if urlStr == "" && rawID != "" {
				urlStr = safeHTTPURL(fmt.Sprintf("%s/organizations/%s/issues/%s/",
					base, url.PathEscape(src.SentryOrg), url.PathEscape(rawID)))
			}
			ref := protocol.ExternalRef{
				Provider:  "sentry",
				Kind:      "issue",
				ID:        fmt.Sprintf("%s/%s/%s", src.SentryOrg, src.SentryProject, idTail),
				Key:       assistant.TruncateUTF8Bytes(key, 128),
				URL:       urlStr,
				Revision:  assistant.TruncateUTF8Bytes(strings.TrimSpace(issue.LastSeen), 128),
				UpdatedAt: updatedMs,
			}
			title := strings.TrimSpace(issue.Title)
			if title == "" {
				title = key
			}
			var summaryLines []string
			var metaFilename, metaFunction, metaType string
			if issue.Metadata != nil {
				metaValue := strings.TrimSpace(issue.Metadata.Value)
				if metaValue == "" {
					metaValue = strings.TrimSpace(issue.Metadata.Title)
				}
				metaType = strings.TrimSpace(issue.Metadata.Type)
				redundant := metaValue == "" ||
					strings.EqualFold(metaValue, title) ||
					(metaType != "" && strings.EqualFold(metaType+": "+metaValue, title))
				if !redundant {
					summaryLines = append(summaryLines, metaValue)
				}
				// The error type leads the labels, so the title keeps only its message.
				if message, ok := strings.CutPrefix(title, metaType+": "); metaType != "" && ok && strings.TrimSpace(message) != "" {
					title = strings.TrimSpace(message)
				}
				metaFilename = strings.TrimSpace(issue.Metadata.Filename)
				metaFunction = strings.TrimSpace(issue.Metadata.Function)
			}
			culprit := strings.TrimSpace(issue.Culprit)
			switch {
			case metaFilename != "" && metaFunction != "":
				summaryLines = append(summaryLines, fmt.Sprintf("Location: %s (%s)", metaFilename, metaFunction))
			case metaFilename != "":
				summaryLines = append(summaryLines, "Location: "+metaFilename)
			case culprit != "":
				summaryLines = append(summaryLines, "Location: "+culprit)
			case metaFunction != "":
				summaryLines = append(summaryLines, "Location: "+metaFunction)
			}
			var metaParts []string
			lvl := strings.TrimSpace(issue.Level)
			if lvl != "" {
				metaParts = append(metaParts, "level="+lvl)
			}
			status := strings.TrimSpace(issue.Status)
			substatus := strings.TrimSpace(issue.Substatus)
			if status != "" {
				if substatus != "" && !strings.EqualFold(substatus, status) {
					metaParts = append(metaParts, "status="+status+"/"+substatus)
				} else {
					metaParts = append(metaParts, "status="+status)
				}
			}
			priority := strings.TrimSpace(issue.Priority)
			if priority != "" {
				metaParts = append(metaParts, "priority="+priority)
			}
			if cnt := strings.TrimSpace(issue.Count); cnt != "" {
				metaParts = append(metaParts, cnt+" events")
			}
			if issue.UserCount > 0 {
				metaParts = append(metaParts, fmt.Sprintf("%d users", issue.UserCount))
			}
			platform := strings.TrimSpace(issue.Platform)
			if platform != "" {
				metaParts = append(metaParts, "platform="+platform)
			}
			if logger := strings.TrimSpace(issue.Logger); logger != "" {
				metaParts = append(metaParts, "logger="+logger)
			}
			if issue.IsUnhandled {
				metaParts = append(metaParts, "unhandled")
			}
			if len(metaParts) > 0 {
				summaryLines = append(summaryLines, strings.Join(metaParts, " · "))
			}
			var seenParts []string
			if first := formatSentryTimestamp(issue.FirstSeen); first != "" {
				seenParts = append(seenParts, "First seen: "+first)
			}
			if last := formatSentryTimestamp(issue.LastSeen); last != "" {
				seenParts = append(seenParts, "Last seen: "+last)
			}
			if len(seenParts) > 0 {
				summaryLines = append(summaryLines, strings.Join(seenParts, " · "))
			}
			var author string
			if issue.AssignedTo != nil {
				author = strings.TrimSpace(issue.AssignedTo.Name)
				if author == "" {
					author = strings.TrimSpace(issue.AssignedTo.Email)
				}
			}
			var labels []string
			seenLabel := make(map[string]bool, 5)
			for _, candidate := range []string{metaType, lvl, priority, platform, status} {
				if candidate == "" {
					continue
				}
				lower := strings.ToLower(candidate)
				if !seenLabel[lower] {
					seenLabel[lower] = true
					labels = append(labels, candidate)
				}
			}
			drafts = append(drafts, assistant.TriageItem{
				Ref:       ref,
				Title:     title,
				Summary:   strings.Join(summaryLines, "\n"),
				Author:    author,
				Labels:    labels,
				UpdatedAt: updatedMs,
			})
		}
		return nil
	})
	return drafts, nextCursor, err
}

// pollProjectSources polls enabled external sources (or a single requested
// sourceID) for projectID. Authenticated reads use host.ConnectorHTTP. Per-source
// errors are captured as sanitized cursor.LastError without blocking other
// sources in the same poll.
func pollProjectSources(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	projectID protocol.ProjectID,
	now time.Time,
	onlySourceID string,
) pollSourcesResult {
	onlySourceID = strings.TrimSpace(onlySourceID)
	return pollSelectedSources(ctx, host, svc, projectID, now, func(src assistant.ProjectSource) bool {
		if onlySourceID != "" {
			return src.ID == onlySourceID && src.Enabled
		}
		return src.Enabled
	})
}

func pollSelectedSources(ctx context.Context, host native.Host, svc *BoardService, projectID protocol.ProjectID, now time.Time, include func(assistant.ProjectSource) bool) pollSourcesResult {
	var res pollSourcesResult
	if host == nil || svc == nil || svc.store == nil {
		return res
	}
	sources, err := svc.store.ListProjectSources(projectID)
	if err != nil || len(sources) == 0 {
		return res
	}
	targets := make([]assistant.ProjectSource, 0, len(sources))
	for _, src := range sources {
		if src.Project == projectID && src.Kind.Polled() && include(src) {
			targets = append(targets, src)
		}
	}
	if len(targets) == 0 {
		return res
	}

	nowMs := now.UnixMilli()
	pollBudget := sourcePollMaxBudget
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl) / 2
		if rem > 0 && rem < pollBudget {
			pollBudget = rem
		}
	}
	pollCtx, cancelPoll := context.WithTimeout(ctx, pollBudget)
	defer cancelPoll()

	accounts, accErr := host.ListConnectorAccounts(pollCtx)
	accountByID := make(map[protocol.ConnectorAccountID]native.ConnectorAccountSummary, len(accounts))
	for _, a := range accounts {
		accountByID[a.ID] = a
	}

	type sourcePollFetch struct {
		src        assistant.ProjectSource
		drafts     []assistant.TriageItem
		nextCursor assistant.SourceCursor
		preErr     error
		pollErr    error
	}
	fetched := make([]sourcePollFetch, len(targets))
	nodeID := host.LocalNodeID()

	fetchOne := func(i int, src assistant.ProjectSource) {
		unlock := svc.lockSourcePoll(projectID, src.ID)
		defer unlock()

		// Reload latest source state/cursor inside the per-source lock so
		// concurrent target resets or prior polls are never overwritten.
		if fresh, ok, err := svc.store.ReadProjectSource(projectID, src.ID); err == nil && ok {
			src = fresh
		}
		out := sourcePollFetch{src: src, nextCursor: src.Cursor}
		account, found := accountByID[src.Account]
		switch {
		case src.Kind == assistant.SourceKindRSSFeed && src.Account == (protocol.ConnectorAccountID{}):
			out.drafts, out.nextCursor, out.pollErr = pollFeed(pollCtx, host, src, now)
		case accErr != nil:
			out.preErr = accErr
		case !found:
			out.preErr = errors.New("connector account is unavailable")
		case !account.Enabled:
			out.preErr = errors.New("connector account is disabled")
		case !connectorAccountMatchesSource(account, src.Kind):
			out.preErr = errors.New("connector account kind does not match source")
		case src.Kind == assistant.SourceKindRSSFeed && !assistant.FeedAccountAllowsURL(src.FeedURL, account.AllowedHosts):
			out.preErr = errors.New("connector account does not allow this feed URL")
		default:
			switch src.Kind {
			case assistant.SourceKindGitHubRepo:
				out.drafts, out.nextCursor, out.pollErr = pollGitHubSource(pollCtx, host, account, src, now)
			case assistant.SourceKindSentryProject:
				out.drafts, out.nextCursor, out.pollErr = pollSentrySource(pollCtx, host, account, src, now)
			default:
				out.drafts, out.nextCursor, out.pollErr = pollEngineeringSource(pollCtx, host, account, src, now)
			}
		}
		fetched[i] = out
	}

	if len(targets) == 1 {
		fetchOne(0, targets[0])
	} else {
		sem := make(chan struct{}, min(sourcePollWorkers, len(targets)))
		var wg sync.WaitGroup
		for i, src := range targets {
			wg.Add(1)
			go func(idx int, source assistant.ProjectSource) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				fetchOne(idx, source)
			}(i, src)
		}
		wg.Wait()
	}

	// Commit cursor updates and triage items sequentially in source order so
	// triage item numbering is deterministic across concurrent network reads.
	seen := make(map[uint64]bool)
	appendChanged := func(changed []assistant.TriageItem) {
		for _, it := range changed {
			if !seen[it.ID] {
				seen[it.ID] = true
				res.NewOrChanged = append(res.NewOrChanged, it)
			}
		}
	}
	setErr := func(srcID, msg string) {
		if res.Errors == nil {
			res.Errors = make(map[string]string)
		}
		res.Errors[srcID] = msg
	}

	for _, f := range fetched {
		res.Polled++
		pollErr := errors.Join(f.preErr, f.pollErr)
		f.nextCursor.LastPolledAt = nowMs
		f.nextCursor.LastError = sanitizeExternalError(pollErr)
		reconcileClosed := pollErr == nil &&
			(f.src.Kind == assistant.SourceKindGitHubRepo || f.src.Kind == assistant.SourceKindSentryProject) &&
			f.src.Cursor.Page == "" && f.src.Cursor.PullsPage == "" && f.src.Cursor.ActionsPage == "" &&
			f.nextCursor.Page == "" && f.nextCursor.PullsPage == "" && f.nextCursor.ActionsPage == "" &&
			(len(f.drafts) > 0 || (f.src.Cursor.ETag == "" && f.src.Cursor.LastModified == "") ||
				f.nextCursor.ETag != f.src.Cursor.ETag || f.nextCursor.LastModified != f.src.Cursor.LastModified)
		changed, applied, err := svc.store.ApplyProjectSourcePollResultReconciled(nodeID, f.src, f.nextCursor, f.drafts, reconcileClosed, nowMs)
		if err != nil {
			setErr(f.src.ID, sanitizeExternalError(err))
			continue
		}
		if !applied {
			continue
		}
		if f.src.Mode == assistant.SourceSmart || f.src.Mode == assistant.SourceAuto {
			ids := make([]uint64, 0, len(changed))
			for _, item := range changed {
				if item.Status == assistant.TriageOpen {
					ids = append(ids, item.ID)
				}
			}
			svc.routeFeedback(ctx, host, f.src, ids...)
		}
		appendChanged(changed)
		if pollErr != nil {
			setErr(f.src.ID, f.nextCursor.LastError)
		}
	}
	return res
}
