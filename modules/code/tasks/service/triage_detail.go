package tasks

import "strings"

// TriageDetailTone classifies visual emphasis for normalized detail facts.
type TriageDetailTone string

const (
	TriageDetailToneNeutral  TriageDetailTone = "neutral"
	TriageDetailToneInfo     TriageDetailTone = "info"
	TriageDetailTonePositive TriageDetailTone = "positive"
	TriageDetailToneCaution  TriageDetailTone = "caution"
	TriageDetailToneNegative TriageDetailTone = "negative"
)

// TriageDetailFact is one short labeled attribute displayed at the top of an
// Inbox issue detail view (e.g. Environment, Release, State, Branch).
type TriageDetailFact struct {
	Label     string           `json:"label"`
	Value     string           `json:"value"`
	SubValue  string           `json:"sub_value,omitempty"`
	CopyValue string           `json:"copy_value,omitempty"`
	Mono      bool             `json:"mono,omitempty"`
	Tone      TriageDetailTone `json:"tone,omitempty"`
}

// TriageDetailKV is one key/value entry inside a structured KV section.
type TriageDetailKV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Mono  bool   `json:"mono,omitempty"`
	Copy  bool   `json:"copy,omitempty"`
}

// TriageDetailEvent is one chronological entry inside a timeline section
// (e.g. issue comments, CI jobs, Sentry breadcrumbs).
type TriageDetailEvent struct {
	Time   string           `json:"time,omitempty"`
	Author string           `json:"author,omitempty"`
	Kind   string           `json:"kind,omitempty"`
	Title  string           `json:"title,omitempty"`
	Body   string           `json:"body,omitempty"`
	Tone   TriageDetailTone `json:"tone,omitempty"`
	Folded int              `json:"folded,omitempty"`
}

// TriageStackFrame is one normalized call-stack row inside a code/stacktrace
// section. When Folded > 0, the row summarizes that many omitted frames.
type TriageStackFrame struct {
	Header      string `json:"header,omitempty"`
	Function    string `json:"function,omitempty"`
	Location    string `json:"location,omitempty"`
	ContextLine string `json:"context_line,omitempty"`
	InApp       bool   `json:"in_app,omitempty"`
	Culprit     bool   `json:"culprit,omitempty"`
	Folded      int    `json:"folded,omitempty"`
}

// TriageDetailSectionKind identifies how a normalized section should render.
type TriageDetailSectionKind string

const (
	TriageDetailSectionMarkdown TriageDetailSectionKind = "markdown"
	TriageDetailSectionCode     TriageDetailSectionKind = "code"
	TriageDetailSectionKV       TriageDetailSectionKind = "kv"
	TriageDetailSectionTimeline TriageDetailSectionKind = "timeline"
)

// TriageDetailSection is a channel-agnostic content block rendered uniformly
// by Inbox detail views regardless of which external provider produced it.
type TriageDetailSection struct {
	ID       string                  `json:"id,omitempty"`
	Kind     TriageDetailSectionKind `json:"kind"`
	Title    string                  `json:"title,omitempty"`
	Language string                  `json:"language,omitempty"`
	Markdown string                  `json:"markdown,omitempty"`
	Code     string                  `json:"code,omitempty"`
	Frames   []TriageStackFrame      `json:"frames,omitempty"`
	Items    []TriageDetailKV        `json:"items,omitempty"`
	Events   []TriageDetailEvent     `json:"events,omitempty"`
}

// TriageDetail is the normalized detail document for a polled external
// TriageItem. Each external source adapter translates its native protocol
// payload into this shared shape so presentation stays provider-agnostic.
type TriageDetail struct {
	ItemID       uint64                `json:"item_id"`
	Revision     string                `json:"revision,omitempty"`
	FetchedAt    int64                 `json:"fetched_at,omitempty"`
	Live         bool                  `json:"live,omitempty"`
	Facts        []TriageDetailFact    `json:"facts,omitempty"`
	BodyMarkdown string                `json:"body_markdown,omitempty"`
	Sections     []TriageDetailSection `json:"sections,omitempty"`
}

// FallbackTriageDetail converts a stored TriageItem into a normalized
// TriageDetail without making network requests.
func FallbackTriageDetail(item TriageItem) TriageDetail {
	summary := strings.TrimSpace(strings.ReplaceAll(item.Summary, "\r\n", "\n"))
	detail := TriageDetail{
		ItemID:       item.ID,
		Revision:     strings.TrimSpace(item.Ref.Revision),
		BodyMarkdown: summary,
		Live:         false,
	}
	if strings.EqualFold(strings.TrimSpace(item.Ref.Provider), "sentry") && summary != "" {
		if parsed, ok := parseSentryFallbackSummary(summary); ok {
			detail.Facts = append(detail.Facts, parsed.Facts...)
			detail.BodyMarkdown = parsed.BodyMarkdown
			detail.Sections = append(detail.Sections, parsed.Sections...)
		}
	}
	if ci := strings.TrimSpace(item.CIState); ci != "" {
		tone := TriageDetailToneNeutral
		switch strings.ToLower(ci) {
		case "failure", "failed", "error", "timed_out":
			tone = TriageDetailToneNegative
		case "success", "passed":
			tone = TriageDetailTonePositive
		case "pending", "in_progress", "queued", "cancelled":
			tone = TriageDetailToneCaution
		}
		detail.Facts = append(detail.Facts, TriageDetailFact{
			Label: "CI",
			Value: ci,
			Tone:  tone,
		})
	}
	return detail
}

func isASCIIUnsignedInt(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseSentryFallbackSummary(summary string) (TriageDetail, bool) {
	var facts []TriageDetailFact
	var kvItems []TriageDetailKV
	var unparsed []string
	seenKV := map[string]bool{}
	addKV := func(k, v string, mono bool) {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		lower := strings.ToLower(k)
		if k == "" || v == "" || seenKV[lower] {
			return
		}
		seenKV[lower] = true
		kvItems = append(kvItems, TriageDetailKV{Key: k, Value: v, Mono: mono})
	}
	structured := false
	for _, rawLine := range strings.Split(summary, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if loc, ok := strings.CutPrefix(line, "Location:"); ok {
			if val := strings.Trim(strings.TrimSpace(loc), "?"); val != "" {
				facts = append(facts, TriageDetailFact{Label: "Location", Value: val, Mono: true})
				structured = true
				continue
			}
		}
		tokens := strings.Split(line, " · ")
		lineMatched := false
		var lineRem []string
		for _, rawTok := range tokens {
			tok := strings.TrimSpace(rawTok)
			if tok == "" {
				continue
			}
			switch {
			case strings.HasPrefix(tok, "First seen:"):
				if val := strings.TrimSpace(strings.TrimPrefix(tok, "First seen:")); val != "" {
					addKV("First seen", val, true)
					lineMatched = true
					continue
				}
			case strings.HasPrefix(tok, "Last seen:"):
				if val := strings.TrimSpace(strings.TrimPrefix(tok, "Last seen:")); val != "" {
					addKV("Last seen", val, true)
					lineMatched = true
					continue
				}
			case strings.EqualFold(tok, "unhandled"):
				addKV("handled", "no", false)
				lineMatched = true
				continue
			}
			if n, ok := strings.CutSuffix(tok, " events"); ok && isASCIIUnsignedInt(strings.TrimSpace(n)) {
				facts = append(facts, TriageDetailFact{Label: "Events", Value: strings.TrimSpace(n), Mono: true})
				lineMatched = true
				continue
			}
			if n, ok := strings.CutSuffix(tok, " event"); ok && isASCIIUnsignedInt(strings.TrimSpace(n)) {
				facts = append(facts, TriageDetailFact{Label: "Events", Value: strings.TrimSpace(n), Mono: true})
				lineMatched = true
				continue
			}
			if n, ok := strings.CutSuffix(tok, " users"); ok && isASCIIUnsignedInt(strings.TrimSpace(n)) {
				facts = append(facts, TriageDetailFact{Label: "Users", Value: strings.TrimSpace(n), Mono: true})
				lineMatched = true
				continue
			}
			if n, ok := strings.CutSuffix(tok, " user"); ok && isASCIIUnsignedInt(strings.TrimSpace(n)) {
				facts = append(facts, TriageDetailFact{Label: "Users", Value: strings.TrimSpace(n), Mono: true})
				lineMatched = true
				continue
			}
			if k, v, ok := strings.Cut(tok, "="); ok {
				k, v = strings.TrimSpace(k), strings.TrimSpace(v)
				if k != "" && v != "" && !strings.ContainsAny(k, " \t") {
					lineMatched = true
					switch strings.ToLower(k) {
					case "level", "priority", "platform", "status":
						facts = append(facts, TriageDetailFact{Label: strings.ToUpper(k[:1]) + strings.ToLower(k[1:]), Value: v})
					default:
						addKV(k, v, false)
					}
					continue
				}
			}
			lineRem = append(lineRem, tok)
		}
		if lineMatched {
			structured = true
			if len(lineRem) > 0 {
				unparsed = append(unparsed, strings.Join(lineRem, " · "))
			}
		} else {
			unparsed = append(unparsed, line)
		}
	}
	if !structured {
		return TriageDetail{}, false
	}
	out := TriageDetail{
		Facts:        facts,
		BodyMarkdown: strings.Join(unparsed, "\n\n"),
	}
	if len(kvItems) > 0 {
		out.Sections = append(out.Sections, TriageDetailSection{
			ID:    "context",
			Kind:  TriageDetailSectionKV,
			Title: "Context & Tags",
			Items: kvItems,
		})
	}
	return out, true
}
