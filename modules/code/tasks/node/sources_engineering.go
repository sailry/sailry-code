package tasksnode

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Include the binding, connector and configured project in the reference so identical
// issue numbers on two installations cannot dispatch writes to each other.
func engineeringRefPrefix(src assistant.ProjectSource) string {
	h := sha256.Sum256([]byte(strings.Join([]string{src.Project.String(), src.ID, src.Account.String(), src.Owner, src.Repo, src.GitLabProjectPath, src.LinearTeamKey, src.JiraProjectKey, src.FeedURL + src.Table}, "\x00")))
	return fmt.Sprintf("%x#", h[:16])
}

type engineeringItem struct {
	id, key, title, summary, link, author, updated, kind string
	labels                                               []string
}

func (e engineeringItem) triage(src assistant.ProjectSource, now time.Time) (assistant.TriageItem, bool) {
	if !validSourcePathSegment(e.id) || strings.TrimSpace(e.title) == "" {
		return assistant.TriageItem{}, false
	}
	at := parseRFC3339Millis(e.updated, now.UnixMilli())
	ref := protocol.ExternalRef{Provider: src.Kind.Provider(), Kind: e.kind, ID: engineeringRefPrefix(src) + e.id, Key: assistant.TruncateUTF8Bytes(e.key, 128), URL: safeHTTPURL(e.link), Revision: assistant.TruncateUTF8Bytes(e.updated, 128), UpdatedAt: at}
	it := assistant.TriageItem{Ref: ref, Title: e.title, Summary: e.summary, Author: e.author, UpdatedAt: at, Labels: e.labels}
	if e.kind == "ci_run" {
		it.CIState = "failed"
	}
	return it, ref.Validate() == nil
}

type pollQuery struct {
	method, endpoint     string
	body                 []byte
	decode               func([]byte) ([]engineeringItem, error)
	etag, modified, page *string
}

func conditionalHeaders(etag, modified, accept string) map[string]string {
	headers := map[string]string{"Accept": accept}
	if etag != "" {
		headers["If-None-Match"] = etag
	}
	if modified != "" {
		headers["If-Modified-Since"] = modified
	}
	return headers
}

func pollEngineeringSource(ctx context.Context, host native.Host, account native.ConnectorAccountSummary, src assistant.ProjectSource, now time.Time) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	if src.Kind == assistant.SourceKindRSSFeed {
		return pollFeed(ctx, host, src, now)
	}
	base, err := connectorAPIBase(account, src.Kind)
	if err != nil {
		return nil, src.Cursor, err
	}
	if src.Kind == assistant.SourceKindBitable {
		return pollBitable(ctx, host, src, base, now)
	}
	if src.Kind.TableSource() {
		return pollTable(ctx, host, src, base, now)
	}
	cursor := src.Cursor
	queries := engineeringQueries(base, src, &cursor)
	var items []assistant.TriageItem
	var failures []error
	for _, q := range queries {
		rows, err := pollEngineeringPages(ctx, host, src, q, now)
		items = append(items, rows...)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return items, cursor, errors.Join(failures...)
}

func pollEngineeringPages(ctx context.Context, h native.Host, src assistant.ProjectSource, q pollQuery, now time.Time) ([]assistant.TriageItem, error) {
	headers := conditionalHeaders(*q.etag, *q.modified, "application/json")
	if q.method == http.MethodPost {
		headers["Content-Type"] = "application/json"
	}
	req := native.HTTPRequest{Method: q.method, URL: q.endpoint, Headers: headers, Body: q.body}
	var items []assistant.TriageItem
	err := readSourcePages(ctx, h, src, req, 5, q.etag, q.modified, q.page, func(body []byte) error {
		rows, err := q.decode(body)
		if err != nil {
			return fmt.Errorf("invalid %s response: %w", src.Kind.Provider(), err)
		}
		for _, r := range rows {
			if it, ok := r.triage(src, now); ok {
				items = append(items, it)
			}
		}
		return nil
	})
	return items, err
}

func engineeringQueries(base string, s assistant.ProjectSource, c *assistant.SourceCursor) []pollQuery {
	repo := url.PathEscape(s.Owner) + "/" + url.PathEscape(s.Repo)
	var out []pollQuery
	add := func(endpoint, kind string, decode func([]byte) ([]engineeringItem, error)) {
		etag, modified, page := &c.ETag, &c.LastModified, &c.Page
		if kind == "pull_request" {
			etag, modified, page = &c.PullsETag, &c.PullsLastModified, &c.PullsPage
		}
		if kind == "ci_run" {
			etag, modified, page = &c.ActionsETag, &c.ActionsLastModified, &c.ActionsPage
		}
		out = append(out, pollQuery{http.MethodGet, base + endpoint, nil, decode, etag, modified, page})
	}
	switch s.Kind {
	case assistant.SourceKindGiteaRepo, assistant.SourceKindGiteeRepo:
		prefix := "/repos/" + repo
		issues, pulls := prefix+"/issues?state=open&sort=updated&direction=desc&per_page=100", prefix+"/pulls?state=open&sort=updated&direction=desc&per_page=100"
		if s.Kind == assistant.SourceKindGiteaRepo {
			issues = "/api/v1" + prefix + "/issues?type=issues&state=open&limit=100&sort=recentupdate"
			pulls = "/api/v1" + prefix + "/issues?type=pulls&state=open&limit=100&sort=recentupdate"
		}
		if s.IncludeIssues {
			add(issues, "issue", decodeForge("issue"))
		}
		if s.IncludePRs {
			add(pulls, "pull_request", decodeForge("pull_request"))
		}
	case assistant.SourceKindGitLabProject:
		prefix := "/api/v4/projects/" + url.PathEscape(s.GitLabProjectPath)
		if s.IncludeIssues {
			add(prefix+"/issues?state=opened&order_by=updated_at&sort=desc&per_page=100", "issue", decodeGitLab("issue"))
		}
		if s.IncludePRs {
			add(prefix+"/merge_requests?state=opened&order_by=updated_at&sort=desc&per_page=100", "pull_request", decodeGitLab("pull_request"))
		}
		if s.IncludeCI {
			add(prefix+"/pipelines?status=failed&per_page=100", "ci_run", decodeGitLab("ci_run"))
		}
	case assistant.SourceKindBitbucketRepo:
		prefix := "/repositories/" + repo
		if s.IncludeIssues {
			add(prefix+"/issues?pagelen=100&sort=-updated_on&q="+url.QueryEscape(`state="new" OR state="open" OR state="on hold"`), "issue", decodeBitbucket("issue"))
		}
		if s.IncludePRs {
			add(prefix+"/pullrequests?state=OPEN&pagelen=50&sort=-updated_on", "pull_request", decodeBitbucket("pull_request"))
		}
		if s.IncludeCI {
			add(prefix+"/pipelines/?pagelen=50&sort=-created_on", "ci_run", decodeBitbucket("ci_run"))
		}
	case assistant.SourceKindLinearTeam:
		state := map[string]any{"type": map[string]any{"nin": []string{"completed", "canceled"}}}
		if len(s.LinearStates) > 0 {
			state = map[string]any{"name": map[string]any{"in": s.LinearStates}}
		}
		filter := map[string]any{"team": map[string]any{"key": map[string]string{"eqIgnoreCase": s.LinearTeamKey}}, "state": state}
		body := graphRequest("query($filter:IssueFilter!,$after:String){issues(first:100,after:$after,filter:$filter,orderBy:updatedAt){pageInfo{hasNextPage endCursor} nodes{id identifier title description url updatedAt creator{name}}}}", map[string]any{"filter": filter})
		out = append(out, pollQuery{http.MethodPost, base, body, decodeLinear, &c.ETag, &c.LastModified, &c.Page})
	case assistant.SourceKindJiraProject:
		jql := "project = " + strconv.Quote(s.JiraProjectKey)
		if s.JiraJQL != "" {
			jql += " AND (" + s.JiraJQL + ")"
		}
		q := url.Values{"jql": {jql + " ORDER BY updated DESC"}, "maxResults": {"100"}, "fields": {"summary,updated,reporter,labels,project"}}
		add("/rest/api/3/search/jql?"+q.Encode(), "issue", decodeJira(base, s.JiraProjectKey))
	}
	return out
}

func graphRequest(query string, vars map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	return b
}

func decodeForge(kind string) func([]byte) ([]engineeringItem, error) {
	return func(raw []byte) ([]engineeringItem, error) {
		var rows []struct {
			Number      json.RawMessage
			Title, Body string
			HTMLURL     string `json:"html_url"`
			Updated     string `json:"updated_at"`
			User        struct{ Login string }
			Labels      []struct{ Name string }
		}
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, err
		}
		var items []engineeringItem
		for _, r := range rows {
			id := strings.Trim(string(r.Number), "\"")
			if !validSourcePathSegment(id) || id == "null" {
				continue
			}
			e := engineeringItem{id: id, key: "#" + id, kind: kind, title: r.Title, summary: r.Body, link: r.HTMLURL, updated: r.Updated, author: r.User.Login}
			for _, l := range r.Labels {
				e.labels = append(e.labels, l.Name)
			}
			items = append(items, e)
		}
		return items, nil
	}
}

func decodeGitLab(kind string) func([]byte) ([]engineeringItem, error) {
	return func(raw []byte) ([]engineeringItem, error) {
		var rows []struct {
			ID, IID                              int64
			Title, Description, Ref, SHA, Status string
			WebURL                               string `json:"web_url"`
			Updated                              string `json:"updated_at"`
			Author                               struct{ Username string }
			Labels                               []string
		}
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, err
		}
		var items []engineeringItem
		for _, r := range rows {
			n := r.IID
			if kind == "ci_run" {
				if r.Status != "failed" {
					continue
				}
				n = r.ID
				r.Title = fmt.Sprintf("Pipeline #%d failed on %s", n, r.Ref)
				r.Description = r.SHA
			}
			if n < 1 {
				continue
			}
			id := strconv.FormatInt(n, 10)
			items = append(items, engineeringItem{id: id, key: "#" + id, kind: kind, title: r.Title, summary: r.Description, link: r.WebURL, updated: r.Updated, author: r.Author.Username, labels: r.Labels})
		}
		return items, nil
	}
}

func decodeBitbucket(kind string) func([]byte) ([]engineeringItem, error) {
	return func(raw []byte) ([]engineeringItem, error) {
		var page struct {
			Values *[]struct {
				ID          int64
				Number      int64 `json:"build_number"`
				UUID, Title string
				Updated     string `json:"updated_on"`
				Completed   string `json:"completed_on"`
				Description string
				Content     struct{ Raw string }
				Summary     struct{ Raw string }
				Links       struct{ HTML struct{ Href string } }
				Author      struct {
					Display string `json:"display_name"`
				}
				Reporter struct {
					Display string `json:"display_name"`
				}
				Creator struct {
					Display string `json:"display_name"`
				}
				State json.RawMessage
			}
		}
		if err := json.Unmarshal(raw, &page); err != nil || page.Values == nil {
			return nil, errors.New("missing Bitbucket values")
		}
		var items []engineeringItem
		for _, r := range *page.Values {
			id := strconv.FormatInt(r.ID, 10)
			key := "#" + id
			summary := r.Content.Raw
			author := r.Author.Display
			switch kind {
			case "ci_run":
				var state struct{ Result struct{ Name string } }
				if json.Unmarshal(r.State, &state) != nil || state.Result.Name != "FAILED" {
					continue
				}
				id = r.UUID
				key = fmt.Sprintf("#%d", r.Number)
				r.Title = fmt.Sprintf("Pipeline #%d failed", r.Number)
				r.Updated = r.Completed
				if author == "" {
					author = r.Creator.Display
				}
			case "issue":
				if r.ID <= 0 {
					continue
				}
				if author == "" {
					author = r.Reporter.Display
				}
			default:
				if r.ID <= 0 {
					continue
				}
				if summary == "" {
					summary = r.Description
				}
				if summary == "" {
					summary = r.Summary.Raw
				}
			}
			items = append(items, engineeringItem{id: id, key: key, kind: kind, title: r.Title, summary: summary, link: r.Links.HTML.Href, updated: r.Updated, author: author})
		}
		return items, nil
	}
}

func decodeLinear(raw []byte) ([]engineeringItem, error) {
	var page struct {
		Errors []json.RawMessage
		Data   struct {
			Issues struct {
				Nodes *[]struct {
					ID, Identifier, Title, Description, URL, UpdatedAt string
					Creator                                            struct{ Name string }
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Errors) > 0 || page.Data.Issues.Nodes == nil {
		return nil, errors.New("Linear issues query failed")
	}
	var items []engineeringItem
	for _, r := range *page.Data.Issues.Nodes {
		items = append(items, engineeringItem{id: r.ID, key: r.Identifier, kind: "issue", title: r.Title, summary: r.Description, link: r.URL, updated: r.UpdatedAt, author: r.Creator.Name})
	}
	return items, nil
}

func decodeJira(base, project string) func([]byte) ([]engineeringItem, error) {
	return func(raw []byte) ([]engineeringItem, error) {
		var page struct {
			Issues *[]struct {
				Key    string
				Fields struct {
					Summary, Updated string
					Project          struct{ Key string }
					Reporter         struct{ DisplayName string }
					Labels           []string
				}
			}
		}
		if err := json.Unmarshal(raw, &page); err != nil || page.Issues == nil {
			return nil, errors.New("missing Jira issues")
		}
		var items []engineeringItem
		for _, r := range *page.Issues {
			if !strings.EqualFold(r.Fields.Project.Key, project) || !strings.HasPrefix(strings.ToUpper(r.Key), strings.ToUpper(project)+"-") {
				continue
			}
			at := r.Fields.Updated
			if tm, err := time.Parse("2006-01-02T15:04:05.000-0700", at); err == nil {
				at = tm.Format(time.RFC3339Nano)
			}
			items = append(items, engineeringItem{id: r.Key, key: r.Key, kind: "issue", title: r.Fields.Summary, link: base + "/browse/" + url.PathEscape(r.Key), updated: at, author: r.Fields.Reporter.DisplayName, labels: r.Fields.Labels})
		}
		return items, nil
	}
}
