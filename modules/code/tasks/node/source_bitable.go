package tasksnode

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
)

func bitableRecords(base string, src assistant.ProjectSource) string {
	app, table, _ := strings.Cut(src.Table, "/")
	return base + "/bitable/v1/apps/" + url.PathEscape(app) + "/tables/" + url.PathEscape(table) + "/records"
}

func bitableText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		var parts []string
		separator := ""
		for _, y := range x {
			// Rich text runs are contiguous. People and selections are distinct values.
			if item, ok := y.(map[string]any); !ok || item["text"] == nil {
				separator = ", "
			}
			if text := bitableText(y); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, separator)
	case map[string]any:
		for _, key := range []string{"text", "name", "link"} {
			if text, ok := x[key].(string); ok {
				return text
			}
		}
	case float64, bool:
		return fmt.Sprint(x)
	}
	return ""
}

//go:embed locales/zh-CN.txt
var tableTitleAliases string

var tableTitleColumns = append([]string{"Title", "title", "Subject", "Name"}, strings.Fields(tableTitleAliases)...)

func tableItem(src assistant.ProjectSource, id string, fields map[string]any) engineeringItem {
	var keys []string
	values := map[string]string{}
	for k, v := range fields {
		if k != src.ResultField {
			if text := strings.TrimSpace(bitableText(v)); text != "" {
				keys = append(keys, k)
				values[k] = text
			}
		}
	}
	sort.Strings(keys)
	title := ""
	for _, k := range tableTitleColumns {
		if values[k] != "" {
			title = k
			break
		}
	}
	if title == "" && len(keys) > 0 {
		title = keys[0]
	}
	var lines []string
	for _, k := range keys {
		if k != title {
			lines = append(lines, k+": "+values[k])
		}
	}
	item := engineeringItem{kind: "issue", id: id, key: id, title: values[title], summary: strings.Join(lines, "\n")}
	if src.Kind == assistant.SourceKindBitable {
		app, table, _ := strings.Cut(src.Table, "/")
		item.link = "https://www.feishu.cn/base/" + app + "?table=" + table + "&record=" + url.QueryEscape(id)
	}
	return item
}

func pollBitable(ctx context.Context, h native.Host, src assistant.ProjectSource, base string, now time.Time) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	cursor := src.Cursor
	var rows []assistant.TriageItem
	seen := map[string]bool{cursor.Page: true}
	for range 5 {
		endpoint := bitableRecords(base, src) + "?page_size=100"
		if cursor.Page != "" {
			endpoint += "&page_token=" + url.QueryEscape(cursor.Page)
		}
		response, err := connectorHTTPWithTimeout(ctx, h, src.Account, native.HTTPRequest{Method: http.MethodGet, URL: endpoint})
		if err != nil {
			return rows, cursor, err
		}
		var page struct {
			Code *int `json:"code"`
			Data *struct {
				More  bool   `json:"has_more"`
				Token string `json:"page_token"`
				Items []struct {
					ID     string         `json:"record_id"`
					Fields map[string]any `json:"fields"`
				} `json:"items"`
			} `json:"data"`
		}
		if response.StatusCode != 200 || json.Unmarshal(response.Body, &page) != nil || page.Code == nil || *page.Code != 0 || page.Data == nil {
			cursor.Page = ""
			return rows, cursor, errors.New("Bitable read failed, check the table link and app permissions")
		}
		for _, r := range page.Data.Items {
			if item, ok := tableItem(src, r.ID, r.Fields).triage(src, now); ok {
				item.Ref.UpdatedAt = 0
				rows = append(rows, item)
			}
		}
		if !page.Data.More {
			cursor.Page = ""
			break
		}
		token := page.Data.Token
		if token == "" || seen[token] || len(token) > assistant.MaxSourcePageBytes {
			cursor.Page = ""
			return rows, cursor, errors.New("invalid Bitable page token")
		}
		seen[token] = true
		cursor.Page = token
	}
	return rows, cursor, nil
}

// A timed out update can have succeeded. Confirm only the same record and
// value, never a different column or another row with a similar title.
func bitableWriteObserved(src assistant.ProjectSource, req native.HTTPRequest, body []byte) bool {
	var sent struct{ Fields map[string]string }
	var result struct {
		Code *int
		Data struct {
			Record struct {
				ID     string `json:"record_id"`
				Fields map[string]any
			}
		}
	}
	if json.Unmarshal(req.Body, &sent) != nil || json.Unmarshal(body, &result) != nil || result.Code == nil || *result.Code != 0 {
		return false
	}
	record := result.Data.Record
	expected := sent.Fields[src.ResultField]
	return validSourcePathSegment(record.ID) && strings.HasSuffix(req.URL, "/records/"+url.PathEscape(record.ID)) && expected != "" && bitableText(record.Fields[src.ResultField]) == expected
}
