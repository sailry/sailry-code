package assistantnode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestEngineeringPollsAndConditionalReads(t *testing.T) {
	fixtures := []struct {
		kind       assistant.SourceKind
		path, body string
	}{
		{assistant.SourceKindGiteeRepo, "/repos/dev/kit/issues", `[{"number":"I12A","title":"Fix","body":"details"}]`},
		{assistant.SourceKindGiteaRepo, "/api/v1/repos/dev/kit/issues", `[{"number":17,"title":"Fix"}]`},
		{assistant.SourceKindGitLabProject, "/api/v4/projects/group%2Fsub%2Frepo/issues", `[{"id":131,"iid":17,"title":"Fix"}]`},
		{assistant.SourceKindBitbucketRepo, "/repositories/dev/kit/issues", `{"values":[{"id":17,"title":"Fix","content":{"raw":"text"}}]}`},
		{assistant.SourceKindLinearTeam, "/graphql", `{"data":{"issues":{"nodes":[{"id":"one","identifier":"ENG-17","title":"Fix"}]}}}`},
		{assistant.SourceKindJiraProject, "/rest/api/3/search/jql", `{"issues":[{"key":"ENG-17","fields":{"summary":"Fix","project":{"key":"ENG"}}},{"key":"OTHER-2","fields":{"summary":"foreign","project":{"key":"OTHER"}}}]}`},
		{assistant.SourceKindRSSFeed, "/feed.xml", `<rss version="2.0"><channel><item><guid>opaque:17</guid><title>Fix</title></item></channel></rss>`},
	}
	for _, fixture := range fixtures {
		t.Run(string(fixture.kind), func(t *testing.T) {
			src := assistant.ProjectSource{ID: "test", Kind: fixture.kind, Account: protocol.ConnectorAccountID{1}, Project: protocol.ProjectID{1}, Owner: "dev", Repo: "kit", Enabled: true, IncludeIssues: true, GitLabProjectPath: "group/sub/repo", JiraProjectKey: "ENG", LinearTeamKey: "ENG", FeedURL: "https://dev.example/feed.xml"}
			account := native.ConnectorAccountSummary{ID: src.Account, AllowedHosts: []string{"dev.example"}, BaseURL: "https://dev.example"}
			if src.Kind == assistant.SourceKindLinearTeam {
				account.BaseURL += "/graphql"
				src.LinearStates = []string{"Triage"}
			}
			host := &p3FakeHost{}
			reads := 0
			host.httpFn = func(_ context.Context, id protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
				reads++
				if id != src.Account || !strings.Contains(req.URL, fixture.path) {
					t.Fatalf("invalid destination: %+v", req)
				}
				if src.Kind == assistant.SourceKindLinearTeam {
					if req.Method != "POST" || !strings.Contains(string(req.Body), `"Triage"`) || !strings.Contains(string(req.Body), `"ENG"`) {
						t.Fatalf("invalid GraphQL query: %+v", req)
					}
				} else if req.Method != "GET" {
					t.Fatal(req.Method)
				}
				if reads == 2 {
					if req.Headers["If-None-Match"] != `"abc"` || req.Headers["If-Modified-Since"] == "" {
						t.Fatalf("missing validators: %v", req.Headers)
					}
					return native.HTTPResponse{StatusCode: 304}, nil
				}
				h := http.Header{}
				h.Set("ETag", `"abc"`)
				h.Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
				return native.HTTPResponse{StatusCode: 200, Body: []byte(fixture.body), Headers: h}, nil
			}
			now := time.Now()
			rows, c, err := pollEngineeringSource(t.Context(), host, account, src, now)
			if err != nil || len(rows) != 1 || rows[0].Ref.Provider != src.Kind.Provider() || rows[0].Title != "Fix" {
				t.Fatalf("unexpected rows %v, %v", rows, err)
			}
			if src.Kind != assistant.SourceKindRSSFeed {
				if _, ok := engineeringIssueID(src, rows[0].Ref); !ok {
					t.Fatal(rows[0].Ref)
				}
				if twoWayActionNeeded(src, rows[0].Ref, protocol.TaskFeedbackAccepted) {
					t.Fatal("read-only source allowed writes")
				}
				other := src
				other.Account = protocol.ConnectorAccountID{2}
				if _, ok := engineeringIssueID(other, rows[0].Ref); ok {
					t.Fatal("issue matched a different account")
				}
			}
			src.Cursor = c
			rows, c2, err := pollEngineeringSource(t.Context(), host, account, src, now)
			if err != nil || len(rows) != 0 || c != c2 || reads != 2 {
				t.Fatalf("304: %v %v", rows, err)
			}
		})
	}
}

func TestEngineeringPRAndPipelineStreams(t *testing.T) {
	for _, kind := range []assistant.SourceKind{assistant.SourceKindGiteeRepo, assistant.SourceKindGiteaRepo, assistant.SourceKindGitLabProject, assistant.SourceKindBitbucketRepo} {
		t.Run(string(kind), func(t *testing.T) {
			repo := assistant.ProjectSource{Kind: kind, Owner: "dev", Repo: "kit", GitLabProjectPath: "dev/kit", IncludePRs: true, IncludeCI: true}
			account := native.ConnectorAccountSummary{BaseURL: "https://dev.example"}
			host := &p3FakeHost{}
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				var body string
				switch {
				case strings.Contains(r.URL, "merge_requests"):
					body = `[{"iid":12,"title":"MR"}]`
				case strings.Contains(r.URL, "/pipelines?"):
					body = `[{"id":72,"status":"failed","ref":"main"}]`
				case strings.Contains(r.URL, "/pipelines/?"):
					body = `{"values":[{"uuid":"{abc}","build_number":3,"state":{"result":{"name":"FAILED"}}},{"uuid":"{success}","state":{"result":{"name":"SUCCESSFUL"}}}]}`
				case strings.Contains(r.URL, "/pullrequests?"):
					body = `{"values":[{"id":12,"title":"PR"}]}`
				case strings.Contains(r.URL, "/pulls?"), strings.Contains(r.URL, "type=pulls"):
					body = `[{"number":12,"title":"PR"}]`
				default:
					t.Fatal(r.URL)
				}
				return native.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
			}
			rows, _, err := pollEngineeringSource(t.Context(), host, account, repo, time.Now())
			if err != nil || len(rows) == 0 || rows[0].Ref.Kind != "pull_request" {
				t.Fatalf("PR: %v %v", rows, err)
			}
			if kind == assistant.SourceKindBitbucketRepo || kind == assistant.SourceKindGitLabProject {
				if len(rows) != 2 || rows[1].CIState != "failed" {
					t.Fatalf("CI: %v", rows)
				}
			}
		})
	}
}

func TestAtomAndFeedFailures(t *testing.T) {
	s := assistant.ProjectSource{Kind: assistant.SourceKindRSSFeed, FeedURL: "https://status.example/feed"}
	xml := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Status</title><link rel="alternate" href="https://status.example/event/1"/><updated>2026-01-07T02:00:00Z</updated></entry></feed>`)
	a, err := decodeFeed(s, xml, time.Now())
	b, _ := decodeFeed(s, xml, time.Now())
	if err != nil || len(a) != 1 || a[0].Ref.ID != b[0].Ref.ID || a[0].Ref.URL != "https://status.example/event/1" {
		t.Fatalf("%+v %v", a, err)
	}
	for _, raw := range []string{"<html/>", "<rss>"} {
		if _, err := decodeFeed(s, []byte(raw), time.Now()); err == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"http://example.com/", "https://name:token@example.com/", "http://169.254.169.254/"} {
		s.FeedURL = raw
		if _, _, err := pollFeed(t.Context(), nil, s, time.Now()); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestEngineeringIssueWritebackUsesOriginalReceipt(t *testing.T) {
	for _, kind := range []assistant.SourceKind{assistant.SourceKindGiteeRepo, assistant.SourceKindGiteaRepo, assistant.SourceKindGitLabProject, assistant.SourceKindBitbucketRepo, assistant.SourceKindLinearTeam, assistant.SourceKindJiraProject} {
		t.Run(string(kind), func(t *testing.T) {
			store := assistant.NewStore(t.TempDir())
			s := assistant.ProjectSource{Kind: kind, Enabled: true, Project: protocol.ProjectID{3}, Account: protocol.ConnectorAccountID{1}, Owner: "dev", Repo: "kit", GitLabProjectPath: "group/sub/repo", LinearTeamKey: "ENG", JiraProjectKey: "ENG", IncludeIssues: true, TwoWay: assistant.SourceTwoWay{CommentOnDone: true, CloseIssueOnDone: true}}
			s, err := store.SaveProjectSource(s, 0)
			if err != nil {
				t.Fatal(err)
			}
			id := "13"
			if kind == assistant.SourceKindGiteeRepo {
				id = "I3A"
			}
			if kind == assistant.SourceKindJiraProject {
				id = "ENG-13"
			}
			ref := protocol.ExternalRef{Provider: kind.Provider(), Kind: "issue", ID: engineeringRefPrefix(s) + id}
			p := sourceSyncBackPayload{Ref: ref, EventKey: "finish", EventKind: "accepted", Title: "Deliver"}
			writes := 0
			host := &p3FakeHost{}
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				reply := `{}`
				switch {
				case strings.Contains(string(r.Body), "query($id:String!"):
					reply = `{"data":{"issue":{"id":"13","team":{"key":"ENG","states":{"nodes":[{"id":"done","type":"completed"}]}}}}}`
				case r.Method == "GET" && strings.HasSuffix(r.URL, "transitions"):
					reply = `{"transitions":[{"id":"4","to":{"statusCategory":{"key":"done"}}}]}`
				case r.Method == "GET" && strings.Contains(r.URL, "?fields=project,status"):
					reply = `{"key":"ENG-13","fields":{"project":{"key":"ENG"}}}`
				default:
					writes++
					if !json.Valid(r.Body) || !strings.HasPrefix(r.URL, "https://dev.example") {
						t.Fatalf("bad write: %+v", r)
					}
					if writes == 1 && !strings.Contains(string(r.Body), "sailry-work:") {
						t.Fatal(string(r.Body))
					}
					if writes == 2 {
						var needle string
						switch kind {
						case assistant.SourceKindGitLabProject:
							needle = "state_event"
							if !strings.Contains(r.URL, "group%2Fsub%2Frepo") {
								t.Fatal(r.URL)
							}
						case assistant.SourceKindBitbucketRepo:
							needle = "resolved"
						case assistant.SourceKindJiraProject:
							needle = "transition"
						case assistant.SourceKindLinearTeam:
							needle = "stateId"
						case assistant.SourceKindGiteeRepo:
							needle = "closed"
							if !strings.HasSuffix(r.URL, "/repos/dev/issues/I3A") {
								t.Fatal(r.URL)
							}
						default:
							needle = "closed"
						}
						if !strings.Contains(string(r.Body), needle) {
							t.Fatal(string(r.Body))
						}
					}
					if kind == assistant.SourceKindLinearTeam {
						reply = `{"data":{"action":{"success":true}}}`
					}
				}
				return native.HTTPResponse{StatusCode: 200, Body: []byte(reply)}, nil
			}
			for _, edit := range []func(*assistant.ProjectSource){
				func(s *assistant.ProjectSource) { s.ID += "other" },
				func(s *assistant.ProjectSource) { s.Project = protocol.ProjectID{4} },
				func(s *assistant.ProjectSource) { s.Account = protocol.ConnectorAccountID{4} },
				func(s *assistant.ProjectSource) { s.Enabled = false },
				func(s *assistant.ProjectSource) { s.TwoWay = assistant.SourceTwoWay{} },
			} {
				other := s
				edit(&other)
				noHTTP := &p3FakeHost{httpFn: func(context.Context, protocol.ConnectorAccountID, native.HTTPRequest) (native.HTTPResponse, error) {
					t.Fatal("feedback escaped its original enabled binding")
					return native.HTTPResponse{}, nil
				}}
				if err := writeEngineeringFeedback(t.Context(), noHTTP, store, other, "https://dev.example", p, protocol.TaskFeedbackAccepted); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				if err := writeEngineeringFeedback(t.Context(), host, store, s, "https://dev.example", p, protocol.TaskFeedbackAccepted); err != nil {
					t.Fatal(err)
				}
			}
			if writes != 2 {
				t.Fatalf("%d writes across replay", writes)
			}
		})
	}
}

func TestEngineeringPartialPageRetryAndJiraServerSearch(t *testing.T) {
	src := assistant.ProjectSource{Kind: assistant.SourceKindGitLabProject, GitLabProjectPath: "dev/kit", IncludeIssues: true}
	account := native.ConnectorAccountSummary{BaseURL: "https://dev.example"}
	host := &p3FakeHost{}
	bad := true
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		if strings.Contains(r.URL, "page=2&") {
			if bad {
				return native.HTTPResponse{StatusCode: 429}, nil
			}
			return native.HTTPResponse{StatusCode: 200, Body: []byte(`[{"iid":2,"title":"second"}]`)}, nil
		}
		headers := http.Header{}
		headers.Set("X-Next-Page", "2")
		headers.Set("ETag", "first")
		return native.HTTPResponse{StatusCode: 200, Headers: headers, Body: []byte(`[{"iid":1,"title":"first"}]`)}, nil
	}
	rows, c, err := pollEngineeringSource(t.Context(), host, account, src, time.Now())
	if len(rows) != 1 || err == nil || c.ETag != "" {
		t.Fatalf("partial response = %+v %+v %v", rows, c, err)
	}
	bad = false
	src.Cursor = c
	rows, c, err = pollEngineeringSource(t.Context(), host, account, src, time.Now())
	if len(rows) != 1 || rows[0].Title != "second" || err != nil || c.ETag != "" || c.Page != "" {
		t.Fatalf("complete response = %+v %+v %v", rows, c, err)
	}
	src = assistant.ProjectSource{Kind: assistant.SourceKindJiraProject, JiraProjectKey: "ENG", JiraJQL: "priority = High"}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		if strings.Contains(r.URL, "/rest/api/3/") {
			return native.HTTPResponse{StatusCode: 404}, nil
		}
		if !strings.Contains(r.URL, "/rest/api/2/search?") || !strings.Contains(r.URL, "priority") {
			t.Fatal(r.URL)
		}
		return native.HTTPResponse{StatusCode: 200, Body: []byte(`{"issues":[{"key":"ENG-2","fields":{"summary":"ticket","project":{"key":"ENG"}}}]}`)}, nil
	}
	rows, _, err = pollEngineeringSource(t.Context(), host, account, src, time.Now())
	if len(rows) != 1 || err != nil {
		t.Fatalf("Server/DC = %+v %v", rows, err)
	}
}

func TestEngineeringPollResumesPastFifthPageAndRechecksDeepChanges(t *testing.T) {
	for _, kind := range []assistant.SourceKind{assistant.SourceKindGitLabProject, assistant.SourceKindLinearTeam, assistant.SourceKindJiraProject} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			store := assistant.NewStore(dir)
			s, err := store.SaveProjectSource(assistant.ProjectSource{
				Kind: kind, Project: protocol.ProjectID{1}, Account: protocol.ConnectorAccountID{1}, Enabled: true,
				GitLabProjectPath: "dev/kit", LinearTeamKey: "DEV", JiraProjectKey: "DEV", IncludeIssues: true,
			}, 0)
			if err != nil {
				t.Fatal(err)
			}
			account := native.ConnectorAccountSummary{BaseURL: "https://dev.example"}
			deepTitle := "six"
			var pages []int
			host := &p3FakeHost{}
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
				var body string
				page := 1
				u, err := url.Parse(req.URL)
				if err != nil {
					t.Fatal(err)
				}
				h := http.Header{}
				h.Set("ETag", "unchanging-first-page")
				if req.Headers["If-None-Match"] != "" {
					return native.HTTPResponse{StatusCode: 304}, nil
				}
				switch kind {
				case assistant.SourceKindGitLabProject:
					if n := u.Query().Get("page"); n != "" {
						page, _ = strconv.Atoi(n)
					}
					if page < 6 {
						h.Set("X-Next-Page", strconv.Itoa(page+1))
					}
					body = fmt.Sprintf(`[{"iid":%d,"title":"ROW"}]`, page)
				case assistant.SourceKindLinearTeam:
					var gql struct{ Variables struct{ After string } }
					if err := json.Unmarshal(req.Body, &gql); err != nil {
						t.Fatal(err)
					}
					if gql.Variables.After != "" {
						page, _ = strconv.Atoi(gql.Variables.After)
					}
					body = fmt.Sprintf(`{"data":{"issues":{"nodes":[{"id":"%d","identifier":"DEV-%d","title":"ROW"}],"pageInfo":{"hasNextPage":%t,"endCursor":"%d"}}}}`, page, page, page < 6, page+1)
				case assistant.SourceKindJiraProject:
					if strings.Contains(u.Path, "/rest/api/3/") {
						return native.HTTPResponse{StatusCode: 404}, nil
					}
					offset, _ := strconv.Atoi(u.Query().Get("startAt"))
					page = offset + 1
					body = fmt.Sprintf(`{"startAt":%d,"maxResults":1,"total":6,"issues":[{"key":"DEV-%d","fields":{"summary":"ROW","project":{"key":"DEV"}}}]}`, offset, page)
				}
				pages = append(pages, page)
				title := "regular"
				if page == 6 {
					title = deepTitle
				}
				return native.HTTPResponse{StatusCode: 200, Headers: h, Body: []byte(strings.Replace(body, "ROW", title, 1))}, nil
			}
			for i := 0; i < 4; i++ {
				// Reopen on each pass so page six also exercises durable recovery.
				store = assistant.NewStore(dir)
				s, _, err = store.ReadProjectSource(s.Project, s.ID)
				if err != nil {
					t.Fatal(err)
				}
				if i == 2 {
					deepTitle = "six updated"
				}
				rows, c, err := pollEngineeringSource(t.Context(), host, account, s, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if i%2 == 0 {
					if len(rows) != 5 || c.Page == "" || c.ETag != "" {
						t.Fatalf("before page six: rows=%d cursor=%+v", len(rows), c)
					}
				} else if len(rows) != 1 || rows[0].Title != deepTitle || c.Page != "" || c.ETag != "" {
					t.Fatalf("last page: rows=%+v cursor=%+v", rows, c)
				}
				if _, ok, err := store.ApplyProjectSourcePollResult(protocol.NodeID{1}, s, c, rows, time.Now().UnixMilli()); err != nil || !ok {
					t.Fatalf("save cursor: %v, %v", ok, err)
				}
			}
			if fmt.Sprint(pages) != "[1 2 3 4 5 6 1 2 3 4 5 6]" {
				t.Fatalf("pages=%v", pages)
			}
		})
	}
}

func TestGitHubAndSentryResumeWithOriginalFilters(t *testing.T) {
	for _, kind := range []assistant.SourceKind{assistant.SourceKindGitHubRepo, assistant.SourceKindSentryProject} {
		t.Run(string(kind), func(t *testing.T) {
			s := assistant.ProjectSource{Kind: kind, Owner: "dev", Repo: "kit", IncludeIssues: true, IncludeCI: true, SentryOrg: "dev", SentryProject: "kit"}
			account := native.ConnectorAccountSummary{BaseURL: "https://dev.example"}
			host := &p3FakeHost{}
			seen := map[string][]int{}
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
				u, err := url.Parse(req.URL)
				if err != nil {
					t.Fatal(err)
				}
				q := u.Query()
				if req.Headers["If-None-Match"] != "" {
					t.Fatal("first-page validator on a multipage listing")
				}
				h := http.Header{}
				h.Set("ETag", "stable")
				key := "page"
				if kind == assistant.SourceKindSentryProject {
					key = "cursor"
				}
				page, _ := strconv.Atoi(q.Get(key))
				if page == 0 {
					page = 1
				}
				seen[u.Path] = append(seen[u.Path], page)
				if page < 6 {
					h.Set("Link", fmt.Sprintf(`<?%s=%d>; rel="next"; results="true"`, key, page+1))
				} else if kind == assistant.SourceKindSentryProject {
					h.Set("Link", `<?cursor=7>; rel="next"; results="false"`)
				}
				body := fmt.Sprintf(`[{"id":"%d","title":"error"}]`, page)
				switch {
				case strings.HasSuffix(u.Path, "/issues"):
					if q.Get("direction") != "desc" || q.Get("since") != "" {
						t.Fatalf("GitHub lower bound changed mid-scan: %s", u)
					}
					body = fmt.Sprintf(`[{"number":%d,"title":"issue","updated_at":"2026-07-02T00:00:00Z"}]`, page)
				case strings.HasSuffix(u.Path, "/actions/runs"):
					body = fmt.Sprintf(`{"workflow_runs":[{"id":%d,"name":"build","conclusion":"failure"}]}`, page)
				}
				return native.HTTPResponse{StatusCode: 200, Headers: h, Body: []byte(body)}, nil
			}
			for i := 0; i < 2; i++ {
				poll := pollGitHubSource
				if kind == assistant.SourceKindSentryProject {
					poll = pollSentrySource
				}
				_, c, err := poll(t.Context(), host, account, s, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if (i == 0) != (c.Page != "") || (kind == assistant.SourceKindGitHubRepo && (i == 0) != (c.ActionsPage != "")) {
					t.Fatal(c)
				}
				s.Cursor = c
			}
			for path, pages := range seen {
				if fmt.Sprint(pages) != "[1 2 3 4 5 6]" {
					t.Fatalf("%s pages %v", path, pages)
				}
			}
		})
	}
}
