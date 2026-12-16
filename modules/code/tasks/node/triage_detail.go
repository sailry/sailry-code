package tasksnode

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	triageDetailCacheMaxEntries = 128
	triageDetailCacheTTL        = 5 * time.Minute
	triageDetailFetchTimeout    = 15 * time.Second
	triageDetailMaxCodeBytes    = 16 * 1024
	triageDetailMaxCommentBytes = 4096
)

type triageDetailCacheKey struct {
	project  protocol.ProjectID
	itemID   uint64
	revision string
}

type triageDetailCacheEntry struct {
	detail    assistant.TriageDetail
	expiresAt time.Time
	touchedAt time.Time
}

type triageDetailCache struct {
	mu      sync.Mutex
	entries map[triageDetailCacheKey]triageDetailCacheEntry
}

func (c *triageDetailCache) get(key triageDetailCacheKey, now time.Time) (assistant.TriageDetail, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return assistant.TriageDetail{}, false
	}
	ent, ok := c.entries[key]
	if !ok {
		return assistant.TriageDetail{}, false
	}
	if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
		delete(c.entries, key)
		return assistant.TriageDetail{}, false
	}
	ent.touchedAt = now
	c.entries[key] = ent
	return ent.detail, true
}

func (c *triageDetailCache) put(key triageDetailCacheKey, detail assistant.TriageDetail, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[triageDetailCacheKey]triageDetailCacheEntry)
	}
	if len(c.entries) >= triageDetailCacheMaxEntries {
		var oldestKey triageDetailCacheKey
		var oldestTime time.Time
		first := true
		for k, v := range c.entries {
			if first || v.touchedAt.Before(oldestTime) {
				oldestKey, oldestTime, first = k, v.touchedAt, false
			}
		}
		if !first {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = triageDetailCacheEntry{
		detail:    detail,
		expiresAt: now.Add(triageDetailCacheTTL),
		touchedAt: now,
	}
}

func (s *BoardService) triageDetails() *triageDetailCache {
	s.detailCacheOnce.Do(func() {
		s.detailCache = &triageDetailCache{}
	})
	return s.detailCache
}

// ReadTriageDetail resolves the normalized TriageDetail for a triage item,
// consulting the bounded in-memory cache first and falling back cleanly to the
// stored summary if live fetching is unavailable or fails.
func (s *BoardService) ReadTriageDetail(
	ctx context.Context,
	host native.Host,
	project protocol.ProjectID,
	itemID uint64,
	refresh bool,
) (assistant.TriageDetail, string, error) {
	if s == nil || s.store == nil {
		return assistant.TriageDetail{}, "", assistant.ErrTriageItemNotFound
	}
	item, ok, err := s.store.ReadTriageItem(itemID)
	if err != nil {
		return assistant.TriageDetail{}, "", err
	}
	if !ok || item.Project != project {
		return assistant.TriageDetail{}, "", assistant.ErrTriageItemNotFound
	}
	fallback := assistant.FallbackTriageDetail(item)
	now := nowOrWall(host)
	key := triageDetailCacheKey{
		project:  project,
		itemID:   item.ID,
		revision: strings.TrimSpace(item.Ref.Revision),
	}
	cache := s.triageDetails()
	if !refresh {
		if cached, hit := cache.get(key, now); hit {
			return cached, "", nil
		}
	}
	if host == nil || strings.TrimSpace(item.SourceID) == "" {
		return fallback, "", nil
	}
	src, found, err := s.store.ReadProjectSource(project, item.SourceID)
	if err != nil || !found || !src.Enabled || !src.Kind.Polled() {
		return fallback, "", nil
	}
	if !sourceSupportsLiveDetail(src.Kind) {
		return fallback, "", nil
	}
	fetchCtx, cancel := context.WithTimeout(ctx, triageDetailFetchTimeout)
	defer cancel()
	accounts, err := host.ListConnectorAccounts(fetchCtx)
	if err != nil {
		return fallback, sanitizeExternalError(err), nil
	}
	var account native.ConnectorAccountSummary
	var hasAccount bool
	for _, acct := range accounts {
		if acct.ID == src.Account {
			account = acct
			hasAccount = true
			break
		}
	}
	if !hasAccount {
		return fallback, "connector account is unavailable", nil
	}
	if !account.Enabled {
		return fallback, "connector account is disabled", nil
	}
	if !connectorAccountMatchesSource(account, src.Kind) {
		return fallback, "connector account kind does not match source", nil
	}
	detail, fetchErr := fetchTriageDetail(fetchCtx, host, account, src, item, now)
	if fetchErr != nil {
		return fallback, sanitizeExternalError(fetchErr), nil
	}
	detail.ItemID = item.ID
	detail.Revision = key.revision
	detail.FetchedAt = now.UnixMilli()
	detail.Live = true
	if strings.TrimSpace(detail.BodyMarkdown) == "" && len(detail.Facts) == 0 && len(detail.Sections) == 0 {
		detail.BodyMarkdown = fallback.BodyMarkdown
	}
	cache.put(key, detail, now)
	return detail, "", nil
}

func sourceSupportsLiveDetail(kind assistant.SourceKind) bool {
	switch kind {
	case assistant.SourceKindSentryProject, assistant.SourceKindGitHubRepo:
		return true
	default:
		return false
	}
}

func fetchTriageDetail(
	ctx context.Context,
	host native.Host,
	account native.ConnectorAccountSummary,
	src assistant.ProjectSource,
	item assistant.TriageItem,
	now time.Time,
) (assistant.TriageDetail, error) {
	switch src.Kind {
	case assistant.SourceKindSentryProject:
		return fetchSentryTriageDetail(ctx, host, account, src, item, now)
	case assistant.SourceKindGitHubRepo:
		return fetchGitHubTriageDetail(ctx, host, account, src, item, now)
	default:
		return assistant.FallbackTriageDetail(item), nil
	}
}

func fetchDetailJSON(ctx context.Context, host native.Host, src assistant.ProjectSource, req native.HTTPRequest) ([]byte, error) {
	resp, err := host.ConnectorHTTP(ctx, src.Account, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractAPIMessage(resp.Body)
		if msg != "" {
			return nil, fmt.Errorf("external API returned HTTP %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("external API returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// --- Sentry adapter ---

type sentryLatestEventPayload struct {
	EventID     string `json:"eventID"`
	DateCreated string `json:"dateCreated"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	Platform    string `json:"platform"`
	Culprit     string `json:"culprit"`
	Release     *struct {
		Version string `json:"version"`
	} `json:"release"`
	User *struct {
		Email     string `json:"email"`
		Username  string `json:"username"`
		ID        string `json:"id"`
		IPAddress string `json:"ip_address"`
	} `json:"user"`
	Tags []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"tags"`
	Entries []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	} `json:"entries"`
}

type sentryExceptionEntry struct {
	Values []struct {
		Type      string `json:"type"`
		Value     string `json:"value"`
		Mechanism *struct {
			Handled *bool `json:"handled"`
		} `json:"mechanism"`
		Stacktrace *struct {
			Frames []sentryFrame `json:"frames"`
		} `json:"stacktrace"`
	} `json:"values"`
}

type sentryFrame struct {
	Filename    string `json:"filename"`
	AbsPath     string `json:"absPath"`
	Module      string `json:"module"`
	Package     string `json:"package"`
	Function    string `json:"function"`
	LineNo      int    `json:"lineNo"`
	ColNo       int    `json:"colNo"`
	ContextLine string `json:"contextLine"`
	InApp       bool   `json:"inApp"`
}

// sentryMaxFrames bounds the frames a stack shows, newest first.
const sentryMaxFrames = 40

// The plain-text fallback and the inspector use the same normalized frames.
func sentryFrameLines(frames []assistant.TriageStackFrame) []string {
	var lines []string
	for _, f := range frames {
		if f.Folded > 0 {
			lines = append(lines, fmt.Sprintf("  … %d frames without symbols", f.Folded))
			continue
		}
		marker := "  "
		if f.InApp {
			marker = "* "
		}
		line := f.Function
		if f.Location != "" {
			line += " (" + f.Location + ")"
		}
		lines = append(lines, marker+line)
		if f.ContextLine != "" {
			lines = append(lines, "    "+f.ContextLine)
		}
	}
	return lines
}

// Native runtimes may repeat the platform as a placeholder in several fields.
func sentrySymbol(value string) string {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "native", "[native]", "(native)", "<native>", "?", "??", "<unknown>":
		return ""
	}
	return value
}

// sentryStructuredFrames turns Sentry frames into structured stack rows
// newest call first, combining module/package prefixes when Sentry splits
// receiver methods like ".Record", folding symbolless runs, and marking the
// primary culprit frame.
func sentryStructuredFrames(frames []sentryFrame) []assistant.TriageStackFrame {
	var out []assistant.TriageStackFrame
	unknown, shown := 0, 0
	fold := func() {
		if unknown > 0 {
			out = append(out, assistant.TriageStackFrame{Folded: unknown})
			unknown = 0
		}
	}
	for i := len(frames) - 1; i >= 0 && shown < sentryMaxFrames; i-- {
		fr := frames[i]
		file := cmp.Or(sentrySymbol(fr.Filename), sentrySymbol(fr.AbsPath))
		fn := sentrySymbol(fr.Function)
		mod := cmp.Or(sentrySymbol(fr.Module), sentrySymbol(fr.Package))
		if mod == fn {
			mod = ""
		}
		if sentryReportingFrame(fn, strings.TrimSpace(fr.AbsPath)+" "+file) {
			continue
		}
		if fn == "" && file == "" && mod == "" {
			unknown++
			continue
		}
		fold()
		usedMod := false
		if strings.HasPrefix(fn, ".") && mod != "" {
			fn = mod + fn
			usedMod = true
		}
		loc := file
		if file != "" && fr.LineNo > 0 {
			loc = fmt.Sprintf("%s:%d", file, fr.LineNo)
			if fr.ColNo > 0 {
				loc = fmt.Sprintf("%s:%d", loc, fr.ColNo)
			}
		} else if loc == "" && mod != "" && !usedMod {
			loc = mod
		}
		if fn == "" {
			fn = loc
			loc = ""
		}
		out = append(out, assistant.TriageStackFrame{
			Function:    fn,
			Location:    loc,
			ContextLine: strings.TrimSpace(fr.ContextLine),
			InApp:       fr.InApp,
		})
		shown++
	}
	fold()
	for i := range out {
		if out[i].InApp {
			out[i].Culprit = true
			break
		}
	}
	return out
}

// sentryReportingFrame reports whether a frame belongs to reporting the
// error, as the Sentry SDK, its backtrace capture and tracing dispatch do,
// rather than to where it happened.
func sentryReportingFrame(function, paths string) bool {
	for _, prefix := range []string{"sentry::", "sentry_", "backtrace::", "tracing::", "tracing_core::", "tracing_subscriber::"} {
		if strings.HasPrefix(function, prefix) {
			return true
		}
	}
	paths = strings.ReplaceAll(paths, "\\", "/")
	for _, part := range []string{"/@sentry/", "/sentry_sdk/", "getsentry/sentry-go", "/sentry-cocoa/", "/sentry-java/"} {
		if strings.Contains(paths, part) {
			return true
		}
	}
	return false
}

// sentryRepeatsTitle reports whether an error's type and message only say
// what the issue's title already does.
func sentryRepeatsTitle(title, typ, msg string) bool {
	title = strings.TrimSpace(title)
	if msg == "" {
		return typ == "" || strings.EqualFold(typ, title)
	}
	return strings.EqualFold(msg, title) || strings.EqualFold(typ+": "+msg, title)
}

type sentryMessageEntry struct {
	Formatted string `json:"formatted"`
	Message   string `json:"message"`
}

type sentryRequestEntry struct {
	Method      string `json:"method"`
	URL         string `json:"url"`
	QueryString any    `json:"query_string"`
}

type sentryBreadcrumbsEntry struct {
	Values []struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Category  string `json:"category"`
		Level     string `json:"level"`
		Message   string `json:"message"`
	} `json:"values"`
}

func sentryIssueIDFromRef(ref protocol.ExternalRef) string {
	id := strings.TrimSpace(ref.ID)
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		id = id[idx+1:]
	}
	if !validSourcePathSegment(id) {
		return ""
	}
	return id
}

func sentryCodeLanguage(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "go", "golang":
		return "go"
	case "python":
		return "python"
	case "javascript", "node":
		return "javascript"
	case "typescript":
		return "typescript"
	case "java", "kotlin":
		return "java"
	case "rust":
		return "rust"
	case "swift", "cocoa":
		return "swift"
	case "ruby":
		return "ruby"
	case "php":
		return "php"
	case "csharp", "dotnet":
		return "csharp"
	default:
		return "text"
	}
}

func sentryLevelTone(level string) assistant.TriageDetailTone {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "fatal", "error":
		return assistant.TriageDetailToneNegative
	case "warning", "warn":
		return assistant.TriageDetailToneCaution
	case "info":
		return assistant.TriageDetailToneInfo
	default:
		return assistant.TriageDetailToneNeutral
	}
}

func fetchSentryTriageDetail(
	ctx context.Context,
	host native.Host,
	account native.ConnectorAccountSummary,
	src assistant.ProjectSource,
	item assistant.TriageItem,
	_ time.Time,
) (assistant.TriageDetail, error) {
	base, err := connectorAPIBase(account, assistant.SourceKindSentryProject)
	if err != nil {
		return assistant.TriageDetail{}, err
	}
	issueID := sentryIssueIDFromRef(item.Ref)
	if issueID == "" {
		return assistant.TriageDetail{}, errors.New("missing Sentry issue ID")
	}
	endpoint := fmt.Sprintf("%s/api/0/issues/%s/events/latest/", base, url.PathEscape(issueID))
	body, err := fetchDetailJSON(ctx, host, src, native.HTTPRequest{
		Method:  http.MethodGet,
		URL:     endpoint,
		Headers: map[string]string{"Accept": "application/json"},
	})
	if err != nil {
		return assistant.TriageDetail{}, err
	}
	var ev sentryLatestEventPayload
	if err := json.Unmarshal(body, &ev); err != nil {
		return assistant.TriageDetail{}, errors.New("invalid Sentry event response")
	}

	tagMap := make(map[string]string, len(ev.Tags))
	for _, t := range ev.Tags {
		k, v := strings.TrimSpace(t.Key), strings.TrimSpace(t.Value)
		if k != "" && v != "" {
			tagMap[strings.ToLower(k)] = v
		}
	}

	var facts []assistant.TriageDetailFact
	// Tags shown as facts stay out of the context section.
	seenKV := make(map[string]bool)
	if lvl := tagMap["level"]; lvl != "" {
		seenKV["level"] = true
		facts = append(facts, assistant.TriageDetailFact{Label: "Level", Value: lvl, Tone: sentryLevelTone(lvl)})
	}
	if env := tagMap["environment"]; env != "" {
		seenKV["environment"] = true
		facts = append(facts, assistant.TriageDetailFact{Label: "Environment", Value: env, Tone: assistant.TriageDetailToneInfo})
	}
	release := ""
	if ev.Release != nil {
		release = strings.TrimSpace(ev.Release.Version)
	}
	if release == "" {
		release = tagMap["release"]
	}
	if release != "" {
		seenKV["release"] = true
		fact := assistant.TriageDetailFact{Label: "Release", Value: release, Mono: true}
		if ver, build, ok := strings.Cut(release, "+"); ok {
			ver, build = strings.TrimSpace(ver), strings.TrimSpace(build)
			if ver != "" && len(build) > 7 {
				fact.Value = ver
				fact.SubValue = build[:7]
				fact.CopyValue = release
			}
		} else if len(release) > 16 {
			fact.CopyValue = release
		}
		facts = append(facts, fact)
	}
	if platform := strings.TrimSpace(ev.Platform); platform != "" {
		facts = append(facts, assistant.TriageDetailFact{Label: "Platform", Value: platform})
	}
	if tx := tagMap["transaction"]; tx != "" {
		seenKV["transaction"] = true
		facts = append(facts, assistant.TriageDetailFact{Label: "Transaction", Value: tx, Mono: true})
	} else if culprit := strings.Trim(strings.TrimSpace(ev.Culprit), "?"); culprit != "" {
		facts = append(facts, assistant.TriageDetailFact{Label: "Location", Value: culprit, Mono: true})
	}

	type stack struct {
		header string
		frames []assistant.TriageStackFrame
	}
	var bodyParts []string
	var stacks []stack
	reported := false
	var reqItems []assistant.TriageDetailKV
	var breadcrumbs []assistant.TriageDetailEvent

	for _, entry := range ev.Entries {
		switch strings.ToLower(strings.TrimSpace(entry.Type)) {
		case "exception":
			var exc sentryExceptionEntry
			if json.Unmarshal(entry.Data, &exc) != nil {
				continue
			}
			for _, val := range exc.Values {
				typ, msg := strings.TrimSpace(val.Type), strings.TrimSpace(val.Value)
				header := typ
				switch {
				case typ != "" && msg != "":
					header = typ + ": " + msg
				case msg != "":
					header = msg
				}
				reported = reported || header != ""
				if header != "" && !sentryRepeatsTitle(item.Title, typ, msg) {
					bodyParts = append(bodyParts, header)
				}
				if val.Stacktrace == nil || len(val.Stacktrace.Frames) == 0 {
					continue
				}
				if frames := sentryStructuredFrames(val.Stacktrace.Frames); len(frames) > 0 {
					stacks = append(stacks, stack{header: header, frames: frames})
				}
			}
		case "message":
			var msg sentryMessageEntry
			if json.Unmarshal(entry.Data, &msg) != nil {
				continue
			}
			text := cmp.Or(strings.TrimSpace(msg.Formatted), strings.TrimSpace(msg.Message))
			reported = reported || text != ""
			if text != "" && !sentryRepeatsTitle(item.Title, "", text) {
				bodyParts = append(bodyParts, text)
			}
		case "request":
			var r sentryRequestEntry
			if json.Unmarshal(entry.Data, &r) != nil {
				continue
			}
			if m := strings.TrimSpace(r.Method); m != "" {
				reqItems = append(reqItems, assistant.TriageDetailKV{Key: "Method", Value: m})
			}
			if u := strings.TrimSpace(r.URL); u != "" {
				reqItems = append(reqItems, assistant.TriageDetailKV{Key: "URL", Value: u})
			}
			if qs, ok := r.QueryString.(string); ok && strings.TrimSpace(qs) != "" {
				reqItems = append(reqItems, assistant.TriageDetailKV{Key: "Query", Value: strings.TrimSpace(qs)})
			}
		case "breadcrumbs":
			var bc sentryBreadcrumbsEntry
			if json.Unmarshal(entry.Data, &bc) != nil {
				continue
			}
			vals := bc.Values
			if len(vals) > 30 {
				vals = vals[len(vals)-30:]
			}
			for _, b := range vals {
				msg := strings.TrimSpace(b.Message)
				cat := strings.TrimSpace(b.Category)
				if cat == "" {
					cat = strings.TrimSpace(b.Type)
				}
				if msg == "" && cat == "" {
					continue
				}
				ts := formatSentryTimestamp(b.Timestamp)
				body := assistant.TruncateUTF8Bytes(msg, 512)
				tone := sentryLevelTone(b.Level)
				if n := len(breadcrumbs); n > 0 {
					prev := &breadcrumbs[n-1]
					if prev.Kind == cat && prev.Tone == tone && prev.Body == body {
						if prev.Folded == 0 {
							prev.Folded = 2
						} else {
							prev.Folded++
						}
						if ts != "" {
							prev.Time = ts
						}
						continue
					}
				}
				breadcrumbs = append(breadcrumbs, assistant.TriageDetailEvent{
					Time: ts,
					Kind: cat,
					Body: body,
					Tone: tone,
				})
			}
			if len(breadcrumbs) > 15 {
				breadcrumbs = breadcrumbs[len(breadcrumbs)-15:]
			}
		}
	}

	if !reported {
		if msg := strings.TrimSpace(ev.Message); msg != "" && !sentryRepeatsTitle(item.Title, "", msg) {
			bodyParts = append(bodyParts, msg)
		}
	}
	bodyParts = slices.Compact(bodyParts)

	// One error's own type and message are the body's or the title's; a
	// chain names each of its errors above its frames.
	var stackLines []string
	var stackFrames []assistant.TriageStackFrame
	for _, st := range stacks {
		if len(stacks) > 1 && st.header != "" {
			if len(stackLines) > 0 {
				stackLines = append(stackLines, "")
			}
			stackLines = append(stackLines, st.header)
		}
		stackLines = append(stackLines, sentryFrameLines(st.frames)...)
		if len(st.frames) > 0 {
			frames := slices.Clone(st.frames)
			if len(stacks) > 1 && st.header != "" {
				frames[0].Header = st.header
			}
			stackFrames = append(stackFrames, frames...)
		}
	}

	var sections []assistant.TriageDetailSection
	if len(stackLines) > 0 {
		sections = append(sections, assistant.TriageDetailSection{
			ID:       "stacktrace",
			Kind:     assistant.TriageDetailSectionCode,
			Title:    "Stack trace",
			Language: sentryCodeLanguage(ev.Platform),
			Code:     assistant.TruncateUTF8Bytes(strings.Join(stackLines, "\n"), triageDetailMaxCodeBytes),
			Frames:   stackFrames,
		})
	}

	var contextItems []assistant.TriageDetailKV
	addKV := func(k, v string) {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		lower := strings.ToLower(k)
		if k == "" || v == "" || seenKV[lower] || len(contextItems) >= 24 {
			return
		}
		seenKV[lower] = true
		mono := false
		copyable := false
		switch lower {
		case "event", "installation_id", "trace_id", "span_id", "request_id", "commit", "release":
			mono, copyable = true, true
		case "event time", "url", "arch", "sailry.reason_code":
			mono = true
		default:
			if strings.HasSuffix(lower, "_id") {
				mono, copyable = true, true
			}
		}
		contextItems = append(contextItems, assistant.TriageDetailKV{Key: k, Value: v, Mono: mono, Copy: copyable})
	}
	if ev.User != nil {
		u := strings.TrimSpace(ev.User.Email)
		if u == "" {
			u = strings.TrimSpace(ev.User.Username)
		}
		if u == "" {
			u = strings.TrimSpace(ev.User.ID)
		}
		if u == "" {
			u = strings.TrimSpace(ev.User.IPAddress)
		}
		addKV("User", u)
	}
	if created := formatSentryTimestamp(ev.DateCreated); created != "" {
		addKV("Event time", created)
	}
	if eid := strings.TrimSpace(ev.EventID); eid != "" {
		if len(eid) > 12 {
			eid = eid[:12]
		}
		addKV("Event", eid)
	}
	if system := cmp.Or(tagMap["os"], tagMap["os.name"]); system != "" {
		facts = append(facts, assistant.TriageDetailFact{Label: "OS", Value: system})
		seenKV["os"], seenKV["os.name"] = true, true
	}
	for _, k := range []string{"runtime", "runtime.name", "browser", "browser.name", "server_name", "url"} {
		if v := tagMap[k]; v != "" {
			addKV(k, v)
		}
	}
	var sortedTagKeys []string
	for k := range tagMap {
		if !seenKV[k] {
			sortedTagKeys = append(sortedTagKeys, k)
		}
	}
	slices.Sort(sortedTagKeys)
	for _, k := range sortedTagKeys {
		addKV(k, tagMap[k])
	}
	summary := assistant.FallbackTriageDetail(item)
	for _, section := range summary.Sections {
		if section.ID != "context" {
			continue
		}
		for _, pair := range section.Items {
			addKV(pair.Key, pair.Value)
		}
	}
	if len(contextItems) > 0 {
		sections = append(sections, assistant.TriageDetailSection{
			ID:    "context",
			Kind:  assistant.TriageDetailSectionKV,
			Title: "Context & Tags",
			Items: contextItems,
		})
	}
	if len(reqItems) > 0 {
		sections = append(sections, assistant.TriageDetailSection{
			ID:    "request",
			Kind:  assistant.TriageDetailSectionKV,
			Title: "Request",
			Items: reqItems,
		})
	}
	if len(breadcrumbs) > 0 {
		sections = append(sections, assistant.TriageDetailSection{
			ID:     "breadcrumbs",
			Kind:   assistant.TriageDetailSectionTimeline,
			Title:  "Breadcrumbs",
			Events: breadcrumbs,
		})
	}

	// The event describes one occurrence. Retain aggregate issue data from the poll.
	for _, fact := range summary.Facts {
		if !slices.ContainsFunc(facts, func(f assistant.TriageDetailFact) bool { return f.Label == fact.Label }) {
			facts = append(facts, fact)
		}
	}
	if !slices.ContainsFunc(facts, func(f assistant.TriageDetailFact) bool { return f.Label == "Location" || f.Label == "Transaction" }) {
		for _, frame := range stackFrames {
			if frame.Culprit && frame.InApp && frame.Function != "" {
				facts = append(facts, assistant.TriageDetailFact{Label: "Location", Value: frame.Function})
				break
			}
		}
	}
	if len(bodyParts) == 0 && summary.BodyMarkdown != "" {
		bodyParts = append(bodyParts, summary.BodyMarkdown)
	}
	return assistant.TriageDetail{
		Facts:        facts,
		BodyMarkdown: strings.Join(bodyParts, "\n\n"),
		Sections:     sections,
	}, nil
}

// --- GitHub adapter ---

type ghIssueDetailPayload struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	Comments    int    `json:"comments"`
	Assignees   []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	Milestone *struct {
		Title string `json:"title"`
	} `json:"milestone"`
}

type ghCommentPayload struct {
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
}

type ghJobsPayload struct {
	Jobs []struct {
		Name        string `json:"name"`
		Status      string `json:"status"`
		Conclusion  string `json:"conclusion"`
		CompletedAt string `json:"completed_at"`
		StartedAt   string `json:"started_at"`
		Steps       []struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"steps"`
	} `json:"jobs"`
}

func githubHeaders() map[string]string {
	return map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	}
}

func fetchGitHubTriageDetail(
	ctx context.Context,
	host native.Host,
	account native.ConnectorAccountSummary,
	src assistant.ProjectSource,
	item assistant.TriageItem,
	_ time.Time,
) (assistant.TriageDetail, error) {
	base, err := connectorAPIBase(account, assistant.SourceKindGitHubRepo)
	if err != nil {
		return assistant.TriageDetail{}, err
	}
	if item.Ref.Kind == "ci_run" {
		return fetchGitHubCIDetail(ctx, host, base, src, item)
	}
	_, numStr, ok := strings.Cut(strings.TrimSpace(item.Ref.ID), "#")
	num, convErr := strconv.Atoi(strings.TrimSpace(numStr))
	if !ok || convErr != nil || num <= 0 {
		return assistant.TriageDetail{}, errors.New("missing GitHub issue number")
	}
	issueURL := fmt.Sprintf("%s/repos/%s/%s/issues/%d",
		base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), num)
	issueBody, err := fetchDetailJSON(ctx, host, src, native.HTTPRequest{
		Method:  http.MethodGet,
		URL:     issueURL,
		Headers: githubHeaders(),
	})
	if err != nil {
		return assistant.TriageDetail{}, err
	}
	var issue ghIssueDetailPayload
	if err := json.Unmarshal(issueBody, &issue); err != nil {
		return assistant.TriageDetail{}, errors.New("invalid GitHub issue response")
	}

	var facts []assistant.TriageDetailFact
	if st := strings.TrimSpace(issue.State); st != "" {
		tone := assistant.TriageDetailToneNeutral
		if strings.EqualFold(st, "open") {
			tone = assistant.TriageDetailTonePositive
		}
		facts = append(facts, assistant.TriageDetailFact{Label: "State", Value: st, Tone: tone})
	}
	if reason := strings.TrimSpace(issue.StateReason); reason != "" {
		facts = append(facts, assistant.TriageDetailFact{Label: "Reason", Value: reason})
	}
	if len(issue.Assignees) > 0 {
		names := make([]string, 0, len(issue.Assignees))
		for _, a := range issue.Assignees {
			if login := strings.TrimSpace(a.Login); login != "" {
				names = append(names, "@"+login)
			}
		}
		if len(names) > 0 {
			facts = append(facts, assistant.TriageDetailFact{Label: "Assignees", Value: strings.Join(names, ", ")})
		}
	}
	if issue.Milestone != nil && strings.TrimSpace(issue.Milestone.Title) != "" {
		facts = append(facts, assistant.TriageDetailFact{Label: "Milestone", Value: strings.TrimSpace(issue.Milestone.Title)})
	}
	if issue.Comments > 0 {
		facts = append(facts, assistant.TriageDetailFact{Label: "Comments", Value: strconv.Itoa(issue.Comments)})
	}

	var sections []assistant.TriageDetailSection
	if issue.Comments > 0 {
		commentsURL := fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments?per_page=20",
			base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), num)
		if rawComments, cErr := fetchDetailJSON(ctx, host, src, native.HTTPRequest{
			Method:  http.MethodGet,
			URL:     commentsURL,
			Headers: githubHeaders(),
		}); cErr == nil {
			var comments []ghCommentPayload
			if json.Unmarshal(rawComments, &comments) == nil && len(comments) > 0 {
				events := make([]assistant.TriageDetailEvent, 0, len(comments))
				for _, cm := range comments {
					text := strings.TrimSpace(strings.ReplaceAll(cm.Body, "\r\n", "\n"))
					if text == "" {
						continue
					}
					author := ""
					if cm.User != nil {
						author = strings.TrimSpace(cm.User.Login)
					}
					events = append(events, assistant.TriageDetailEvent{
						Time:   formatSentryTimestamp(cm.CreatedAt),
						Author: author,
						Body:   assistant.TruncateUTF8Bytes(text, triageDetailMaxCommentBytes),
					})
				}
				if len(events) > 0 {
					sections = append(sections, assistant.TriageDetailSection{
						ID:     "comments",
						Kind:   assistant.TriageDetailSectionTimeline,
						Title:  "Comments",
						Events: events,
					})
				}
			}
		}
	}

	return assistant.TriageDetail{
		Facts:        facts,
		BodyMarkdown: strings.TrimSpace(strings.ReplaceAll(issue.Body, "\r\n", "\n")),
		Sections:     sections,
	}, nil
}

func fetchGitHubCIDetail(
	ctx context.Context,
	host native.Host,
	base string,
	src assistant.ProjectSource,
	item assistant.TriageItem,
) (assistant.TriageDetail, error) {
	_, runStr, ok := strings.Cut(strings.TrimSpace(item.Ref.ID), "@")
	runID, convErr := strconv.ParseInt(strings.TrimSpace(runStr), 10, 64)
	if !ok || convErr != nil || runID <= 0 {
		return assistant.TriageDetail{}, errors.New("missing GitHub workflow run ID")
	}
	jobsURL := fmt.Sprintf("%s/repos/%s/%s/actions/runs/%d/jobs?per_page=30",
		base, url.PathEscape(src.Owner), url.PathEscape(src.Repo), runID)
	rawJobs, err := fetchDetailJSON(ctx, host, src, native.HTTPRequest{
		Method:  http.MethodGet,
		URL:     jobsURL,
		Headers: githubHeaders(),
	})
	if err != nil {
		return assistant.TriageDetail{}, err
	}
	var payload ghJobsPayload
	if err := json.Unmarshal(rawJobs, &payload); err != nil {
		return assistant.TriageDetail{}, errors.New("invalid GitHub jobs response")
	}

	var facts []assistant.TriageDetailFact
	if ci := strings.TrimSpace(item.CIState); ci != "" {
		tone := assistant.TriageDetailToneNegative
		if strings.EqualFold(ci, "success") {
			tone = assistant.TriageDetailTonePositive
		}
		facts = append(facts, assistant.TriageDetailFact{Label: "Status", Value: ci, Tone: tone})
	}
	if rev := strings.TrimSpace(item.Ref.Revision); rev != "" {
		short := rev
		if len(short) > 12 {
			short = short[:12]
		}
		facts = append(facts, assistant.TriageDetailFact{Label: "Commit", Value: short, CopyValue: rev, Mono: true})
	}

	events := make([]assistant.TriageDetailEvent, 0, len(payload.Jobs))
	for _, job := range payload.Jobs {
		state := strings.TrimSpace(job.Conclusion)
		if state == "" {
			state = strings.TrimSpace(job.Status)
		}
		tone := assistant.TriageDetailToneNeutral
		switch strings.ToLower(state) {
		case "failure", "timed_out":
			tone = assistant.TriageDetailToneNegative
		case "success":
			tone = assistant.TriageDetailTonePositive
		case "cancelled", "skipped":
			tone = assistant.TriageDetailToneCaution
		}
		var failedSteps []string
		for _, step := range job.Steps {
			if strings.EqualFold(strings.TrimSpace(step.Conclusion), "failure") {
				if name := strings.TrimSpace(step.Name); name != "" {
					failedSteps = append(failedSteps, name)
				}
			}
		}
		body := ""
		if len(failedSteps) > 0 {
			body = "Failed steps: " + strings.Join(failedSteps, ", ")
		}
		ts := formatSentryTimestamp(job.CompletedAt)
		if ts == "" {
			ts = formatSentryTimestamp(job.StartedAt)
		}
		events = append(events, assistant.TriageDetailEvent{
			Time:  ts,
			Kind:  state,
			Title: strings.TrimSpace(job.Name),
			Body:  body,
			Tone:  tone,
		})
	}

	var sections []assistant.TriageDetailSection
	if len(events) > 0 {
		sections = append(sections, assistant.TriageDetailSection{
			ID:     "jobs",
			Kind:   assistant.TriageDetailSectionTimeline,
			Title:  "Jobs",
			Events: events,
		})
	}

	return assistant.TriageDetail{
		Facts:        facts,
		BodyMarkdown: strings.TrimSpace(strings.ReplaceAll(item.Summary, "\r\n", "\n")),
		Sections:     sections,
	}, nil
}
