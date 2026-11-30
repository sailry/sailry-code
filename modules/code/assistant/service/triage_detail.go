package assistant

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
	detail := TriageDetail{
		ItemID:       item.ID,
		Revision:     strings.TrimSpace(item.Ref.Revision),
		BodyMarkdown: strings.TrimSpace(strings.ReplaceAll(item.Summary, "\r\n", "\n")),
		Live:         false,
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
