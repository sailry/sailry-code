package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
)

func validPageURL(current *url.URL, target string) (*url.URL, bool) {
	next, err := current.Parse(target)
	if err != nil || next.User != nil || next.Fragment != "" || next.Scheme != current.Scheme || !strings.EqualFold(next.Host, current.Host) || next.EscapedPath() != current.EscapedPath() {
		return nil, false
	}
	return next, true
}

func sourceNextLink(current *url.URL, header string) string {
	for _, part := range strings.Split(header, ",") {
		target, meta, ok := strings.Cut(strings.TrimSpace(part), ">")
		if !ok || !strings.HasPrefix(target, "<") {
			continue
		}
		if (strings.Contains(meta, `rel="next"`) || strings.Contains(meta, `rel=next`)) && !strings.Contains(meta, `results="false"`) {
			if next, ok := validPageURL(current, strings.TrimPrefix(target, "<")); ok {
				return next.String()
			}
		}
	}
	return ""
}

// Persist only provider pagination parameters. Rebuild every URL, filter and
// GraphQL document from the current binding, including after a process restart.
func nextSourcePage(kind assistant.SourceKind, req native.HTTPRequest, resp native.HTTPResponse) (string, error) {
	current, err := url.Parse(req.URL)
	if err != nil {
		return "", err
	}
	params := url.Values{}
	var nextURL string
	switch kind {
	case assistant.SourceKindLinearTeam:
		var v struct {
			Data struct {
				Issues struct {
					PageInfo struct {
						HasNextPage bool
						EndCursor   string
					}
				}
			}
		}
		if err := json.Unmarshal(resp.Body, &v); err != nil {
			return "", err
		}
		info := v.Data.Issues.PageInfo
		if info.HasNextPage {
			if info.EndCursor == "" {
				return "", errors.New("Linear returned an empty page cursor")
			}
			params.Set("after", info.EndCursor)
		}
	case assistant.SourceKindJiraProject:
		var v struct {
			NextPageToken              string
			Total, StartAt, MaxResults int
		}
		if err := json.Unmarshal(resp.Body, &v); err != nil {
			return "", err
		}
		if v.NextPageToken != "" {
			params.Set("nextPageToken", v.NextPageToken)
		} else if strings.Contains(current.Path, "/rest/api/2/") && v.MaxResults > 0 && v.StartAt+v.MaxResults < v.Total {
			params.Set("startAt", strconv.Itoa(v.StartAt+v.MaxResults))
		}
	case assistant.SourceKindBitbucketRepo:
		var v struct{ Next string }
		if err := json.Unmarshal(resp.Body, &v); err != nil {
			return "", err
		}
		nextURL = v.Next
	default:
		nextURL = sourceNextLink(current, resp.Headers.Get("Link"))
		if nextURL == "" {
			if n, err := strconv.Atoi(resp.Headers.Get("X-Next-Page")); err == nil && n > 1 {
				params.Set("page", strconv.Itoa(n))
			}
		}
	}
	if nextURL != "" {
		next, ok := validPageURL(current, nextURL)
		if !ok {
			return "", errors.New("invalid feedback pagination URL")
		}
		query := next.Query()
		for _, k := range []string{"page", "cursor", "after", "before", "id_after", "id_before"} {
			if v := query.Get(k); v != "" {
				params.Set(k, v)
			}
		}
		if len(params) == 0 {
			return "", errors.New("unsupported feedback pagination token")
		}
	}
	if len(params) > 0 && kind == assistant.SourceKindGitHubRepo && strings.HasSuffix(current.Path, "/issues") {
		// UpdatedSince advances as rows are stored. Keep the query's original
		// lower bound and direction until its last page has been consumed.
		params.Set("direction", current.Query().Get("direction"))
		if since := current.Query().Get("since"); since != "" {
			params.Set("since", since)
		}
	}
	page := params.Encode()
	if len(page) > assistant.MaxSourcePageBytes {
		return "", errors.New("feedback pagination token too long")
	}
	return page, nil
}

func applySourcePage(kind assistant.SourceKind, req *native.HTTPRequest, page string) error {
	delete(req.Headers, "If-None-Match")
	delete(req.Headers, "If-Modified-Since")
	params, err := url.ParseQuery(page)
	if err != nil {
		return err
	}
	if kind == assistant.SourceKindLinearTeam {
		var v struct {
			Query     string
			Variables map[string]any
		}
		if err := json.Unmarshal(req.Body, &v); err != nil {
			return err
		}
		v.Variables["after"] = params.Get("after")
		req.Body = graphRequest(v.Query, v.Variables)
		return nil
	}
	u, err := url.Parse(req.URL)
	if err != nil {
		return err
	}
	q := u.Query()
	for _, k := range []string{"page", "cursor", "after", "before", "id_after", "id_before", "nextPageToken", "startAt"} {
		q.Del(k)
		if v := params.Get(k); v != "" {
			q.Set(k, v)
		}
	}
	if kind == assistant.SourceKindGitHubRepo && strings.HasSuffix(u.Path, "/issues") {
		q.Del("since")
		if v := params.Get("since"); v != "" {
			q.Set("since", v)
		}
		q.Set("direction", params.Get("direction"))
	}
	if kind == assistant.SourceKindJiraProject && params.Has("startAt") {
		u.Path = strings.Replace(u.Path, "/rest/api/3/search/jql", "/rest/api/2/search", 1)
	}
	u.RawQuery = q.Encode()
	req.URL = u.String()
	return nil
}

func readSourcePages(ctx context.Context, h native.Host, s assistant.ProjectSource, req native.HTTPRequest, limit int, etag, modified, page *string, consume func([]byte) error) error {
	for n := 0; n < limit; n++ {
		if *page != "" {
			if err := applySourcePage(s.Kind, &req, *page); err != nil {
				*page, *etag, *modified = "", "", ""
				return err
			}
		}
		resp, err := connectorHTTPWithTimeout(ctx, h, s.Account, req)
		if err == nil && s.Kind == assistant.SourceKindJiraProject && strings.Contains(req.URL, "/rest/api/3/search/jql?") && (resp.StatusCode == 404 || resp.StatusCode == 405) {
			req.URL = strings.Replace(req.URL, "/rest/api/3/search/jql?", "/rest/api/2/search?", 1)
			resp, err = connectorHTTPWithTimeout(ctx, h, s.Account, req)
		}
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusNotModified && *page == "" {
			return nil
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if *page != "" && (resp.StatusCode == 400 || resp.StatusCode == 404 || resp.StatusCode == 410 || resp.StatusCode == 422) {
				*page, *etag, *modified = "", "", ""
			}
			if s.Kind == assistant.SourceKindBitbucketRepo && strings.HasPrefix(req.URL, "https://api.bitbucket.org/") && strings.Contains(req.URL, "/issues?") && (resp.StatusCode == 404 || resp.StatusCode == 410) {
				return errors.New("Bitbucket Cloud retired its native issue tracker; configure Jira for issues")
			}
			message := fmt.Sprintf("%s API returned HTTP %d", s.Kind.Provider(), resp.StatusCode)
			if detail := extractAPIMessage(resp.Body); detail != "" {
				message += ": " + detail
			}
			return errors.New(message)
		}
		if err := consume(resp.Body); err != nil {
			if *page != "" {
				*page, *etag, *modified = "", "", ""
			}
			return err
		}
		next, err := nextSourcePage(s.Kind, req, resp)
		if err != nil {
			return err
		}
		if *page == "" && next == "" {
			*etag, *modified = resp.Headers.Get("ETag"), resp.Headers.Get("Last-Modified")
		} else {
			// A first-page validator cannot describe changes on later pages.
			*etag, *modified = "", ""
		}
		if next != "" && *page == next {
			*page, *etag, *modified = "", "", ""
			return errors.New("feedback pagination repeated its cursor")
		}
		*page = next
		if next == "" {
			return nil
		}
	}
	return nil
}
