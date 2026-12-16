package tasksnode

import (
	"context"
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
)

// Tencent and WeCom address cells by column title. DingTalk exposes fields
// directly and uses an opaque page token instead of a numeric offset.
const weComTitleKey = "CELL_VALUE_KEY_TYPE_FIELD_TITLE"

type tableRecord struct {
	ID        string         `json:"id,omitempty"`
	TencentID string         `json:"recordID,omitempty"`
	WeComID   string         `json:"record_id,omitempty"`
	Values    map[string]any `json:"values,omitempty"`
	Fields    map[string]any `json:"fields,omitempty"`
}

func (r tableRecord) row(kind assistant.SourceKind) (string, map[string]any) {
	switch kind {
	case assistant.SourceKindTencentDocs:
		return r.TencentID, r.Values
	case assistant.SourceKindWeComTable:
		return r.WeComID, r.Values
	default:
		return r.ID, r.Fields
	}
}

type sheetPage struct {
	Records []tableRecord
	HasMore bool
	Next    int
}

type sheetResponse struct {
	Ret       *int
	Data      struct{ GetRecords, UpdateRecords *sheetPage }
	ErrCode   *int
	More      bool `json:"has_more"`
	Next      int
	Records   []tableRecord
	HasMore   bool
	NextToken string
	Value     []tableRecord
}

func tableEndpoint(base string, src assistant.ProjectSource) string {
	doc, sheet, _ := strings.Cut(src.Table, "/")
	switch src.Kind {
	case assistant.SourceKindTencentDocs:
		return base + "/files/" + url.PathEscape(doc) + "/sheets/" + url.PathEscape(sheet)
	case assistant.SourceKindDingTable:
		return base + "/bases/" + url.PathEscape(doc) + "/sheets/" + url.PathEscape(sheet) + "/records"
	default:
		return base
	}
}

func weComParams(src assistant.ProjectSource) map[string]any {
	doc, sheet, _ := strings.Cut(src.Table, "/")
	return map[string]any{"docid": doc, "sheet_id": sheet, "key_type": weComTitleKey}
}

func readTable(ctx context.Context, h native.Host, src assistant.ProjectSource, endpoint, page, id string) ([]tableRecord, string, error) {
	invalid := fmt.Errorf("%s read failed, check the table IDs and account permissions", src.Kind.Provider())
	offset := 0
	if page != "" && src.Kind != assistant.SourceKindDingTable {
		var err error
		if offset, err = strconv.Atoi(page); err != nil || offset < 0 {
			return nil, "", invalid
		}
	}
	req := native.HTTPRequest{Method: http.MethodPost, URL: endpoint, Headers: map[string]string{"Content-Type": "application/json"}}
	var params map[string]any
	switch src.Kind {
	case assistant.SourceKindTencentDocs:
		query := map[string]any{"offset": offset, "limit": 100}
		if id != "" {
			query["recordIDs"] = []string{id}
		}
		params = map[string]any{"getRecords": query}
	case assistant.SourceKindWeComTable:
		req.URL += "/get_records"
		params = weComParams(src)
		params["offset"], params["limit"] = offset, 100
		if id != "" {
			params["record_ids"] = []string{id}
		}
	case assistant.SourceKindDingTable:
		if id != "" {
			req.Method = http.MethodGet
			req.URL += "/" + url.PathEscape(id)
		} else {
			req.URL += "/list"
			params = map[string]any{"maxResults": 100}
			if page != "" {
				params["nextToken"] = page
			}
		}
	default:
		return nil, "", invalid
	}
	if params != nil {
		req.Body, _ = json.Marshal(params)
	}
	resp, err := connectorHTTPWithTimeout(ctx, h, src.Account, req)
	if err != nil {
		return nil, page, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", invalid
	}
	if src.Kind == assistant.SourceKindDingTable && id != "" {
		var row tableRecord
		if json.Unmarshal(resp.Body, &row) != nil || row.ID != id {
			return nil, "", invalid
		}
		return []tableRecord{row}, "", nil
	}
	var result sheetResponse
	if json.Unmarshal(resp.Body, &result) != nil {
		return nil, "", invalid
	}
	var data sheetPage
	switch src.Kind {
	case assistant.SourceKindTencentDocs:
		if result.Ret == nil || *result.Ret != 0 || result.Data.GetRecords == nil {
			return nil, "", invalid
		}
		data = *result.Data.GetRecords
	case assistant.SourceKindWeComTable:
		if result.ErrCode == nil || *result.ErrCode != 0 {
			return nil, "", invalid
		}
		data = sheetPage{result.Records, result.More, result.Next}
	case assistant.SourceKindDingTable:
		if result.Records == nil || result.HasMore && result.NextToken == "" {
			return nil, "", invalid
		}
		if result.HasMore {
			return result.Records, result.NextToken, nil
		}
		return result.Records, "", nil
	}
	if !data.HasMore {
		return data.Records, "", nil
	}
	if data.Next <= offset {
		return nil, "", errors.New("invalid table offset")
	}
	return data.Records, strconv.Itoa(data.Next), nil
}

func pollTable(ctx context.Context, h native.Host, src assistant.ProjectSource, base string, now time.Time) ([]assistant.TriageItem, assistant.SourceCursor, error) {
	cursor := src.Cursor
	endpoint := tableEndpoint(base, src)
	seen := map[string]bool{cursor.Page: true}
	var rows []assistant.TriageItem
	for range 5 {
		records, next, err := readTable(ctx, h, src, endpoint, cursor.Page, "")
		if err != nil {
			cursor.Page = next
			return rows, cursor, err
		}
		for _, record := range records {
			id, fields := record.row(src.Kind)
			if !validSourcePathSegment(id) {
				cursor.Page = ""
				return rows, cursor, errors.New("invalid table record ID")
			}
			if item, ok := tableItem(src, id, fields).triage(src, now); ok {
				item.Ref.UpdatedAt = 0
				rows = append(rows, item)
			}
		}
		cursor.Page = next
		if next == "" {
			break
		}
		if seen[next] || len(next) > assistant.MaxSourcePageBytes {
			cursor.Page = ""
			return rows, cursor, errors.New("invalid table page token")
		}
		seen[next] = true
	}
	return rows, cursor, nil
}

func tableUpdate(src assistant.ProjectSource, base, id, text string) engineeringWrite {
	endpoint := tableEndpoint(base, src)
	values := map[string]any{src.ResultField: []map[string]string{{"type": "text", "text": text}}}
	switch src.Kind {
	case assistant.SourceKindTencentDocs:
		records := []tableRecord{{TencentID: id, Values: values}}
		return engineeringWrite{http.MethodPost, endpoint, map[string]any{"updateRecords": map[string]any{"records": records}}}
	case assistant.SourceKindWeComTable:
		params := weComParams(src)
		params["records"] = []tableRecord{{WeComID: id, Values: values}}
		return engineeringWrite{http.MethodPost, endpoint + "/update_records", params}
	default:
		records := []tableRecord{{ID: id, Fields: map[string]any{src.ResultField: text}}}
		return engineeringWrite{http.MethodPut, endpoint, map[string]any{"records": records}}
	}
}

func tableWriteTarget(src assistant.ProjectSource, req native.HTTPRequest) (string, string) {
	var body struct {
		Records       []tableRecord
		UpdateRecords sheetPage
	}
	if json.Unmarshal(req.Body, &body) != nil {
		return "", ""
	}
	if src.Kind == assistant.SourceKindTencentDocs {
		body.Records = body.UpdateRecords.Records
	}
	if len(body.Records) != 1 {
		return "", ""
	}
	id, fields := body.Records[0].row(src.Kind)
	return id, bitableText(fields[src.ResultField])
}

// A 200 response may contain an application error. A missing receipt is
// ambiguous and is reconciled by reading the exact record on redelivery.
func tableReceipt(src assistant.ProjectSource, req native.HTTPRequest, body []byte) string {
	var result sheetResponse
	if json.Unmarshal(body, &result) != nil {
		return "unknown"
	}
	var records []tableRecord
	switch src.Kind {
	case assistant.SourceKindTencentDocs:
		if result.Ret == nil {
			return "unknown"
		}
		if *result.Ret != 0 {
			return "failed"
		}
		if result.Data.UpdateRecords != nil {
			records = result.Data.UpdateRecords.Records
		}
	case assistant.SourceKindWeComTable:
		if result.ErrCode == nil {
			return "unknown"
		}
		if *result.ErrCode != 0 {
			return "failed"
		}
		records = result.Records
	case assistant.SourceKindDingTable:
		records = result.Value
	}
	if len(records) == 1 {
		got, _ := records[0].row(src.Kind)
		want, _ := tableWriteTarget(src, req)
		if got != "" && got == want {
			return "succeeded"
		}
	}
	return "unknown"
}

func observedTableUpdate(ctx context.Context, h native.Host, src assistant.ProjectSource, req native.HTTPRequest) bool {
	id, want := tableWriteTarget(src, req)
	if !validSourcePathSegment(id) || want == "" {
		return false
	}
	endpoint := req.URL
	if src.Kind == assistant.SourceKindWeComTable {
		endpoint = strings.TrimSuffix(endpoint, "/update_records")
	}
	rows, _, err := readTable(ctx, h, src, endpoint, "", id)
	if err != nil || len(rows) != 1 {
		return false
	}
	got, fields := rows[0].row(src.Kind)
	return got == id && bitableText(fields[src.ResultField]) == want
}
