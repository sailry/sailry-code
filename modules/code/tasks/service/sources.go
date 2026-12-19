package tasks

import (
	"errors"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// SourceKind identifies the external issue/CI tracker polled by a ProjectSource.
type SourceKind string

const (
	SourceKindGitHubRepo    SourceKind = "github_repo"
	SourceKindGiteeRepo     SourceKind = "gitee_repo"
	SourceKindGitLabProject SourceKind = "gitlab_project"
	SourceKindGiteaRepo     SourceKind = "gitea_repo"
	SourceKindBitbucketRepo SourceKind = "bitbucket_repo"
	SourceKindLinearTeam    SourceKind = "linear_team"
	SourceKindJiraProject   SourceKind = "jira_project"
	SourceKindTencentDocs   SourceKind = "tencentdocs_table"
	SourceKindDingTable     SourceKind = "dingtable_table"
	SourceKindWeComTable    SourceKind = "wecomtable_table"
	SourceKindBitable       SourceKind = "bitable_table"
	SourceKindWebhook       SourceKind = "webhook"
	SourceKindRSSFeed       SourceKind = "rss_feed"
	SourceKindFeishu        SourceKind = "feishu"
	SourceKindPlugin        SourceKind = "plugin"
	SourceKindChannel       SourceKind = "channel"
	SourceKindSentryProject SourceKind = "sentry_project"
)

func (k SourceKind) TableSource() bool {
	return k == SourceKindBitable || k == SourceKindTencentDocs || k == SourceKindDingTable || k == SourceKindWeComTable
}

func (k SourceKind) valid() bool {
	return k.Polled() || k == SourceKindWebhook || k == SourceKindFeishu || k.Channel()
}

func (k SourceKind) ConnectorKind() protocol.ConnectorKind {
	switch k {
	case SourceKindTencentDocs, SourceKindDingTable, SourceKindWeComTable, SourceKindBitable, SourceKindGitHubRepo, SourceKindGiteeRepo, SourceKindGiteaRepo, SourceKindBitbucketRepo, SourceKindGitLabProject, SourceKindJiraProject, SourceKindLinearTeam, SourceKindSentryProject:
		provider, _, _ := strings.Cut(string(k), "_")
		return protocol.ConnectorKind(provider)
	}
	return ""
}
func (k SourceKind) Provider() string {
	if k == SourceKindRSSFeed {
		return "rss"
	}
	return string(k.ConnectorKind())
}
func (k SourceKind) Polled() bool { return k.Provider() != "" }

const (
	TriageOpen      = "open"
	TriagePromoted  = "promoted"
	TriageDismissed = "dismissed"

	MaxProjectSources     = 8
	MaxProjectTriageItems = 500

	maxSourceIDBytes      = 128
	maxSourceTokenBytes   = 128
	maxSourceBranchBytes  = 256
	maxSourceQueryBytes   = 512
	maxSourceLabels       = 20
	maxSourceLabelBytes   = 64
	maxSourceCursorBytes  = 256
	MaxSourcePageBytes    = 8192
	maxSourceErrorBytes   = 512
	maxTriageKeyBytes     = 384
	maxTriageTitleBytes   = 256
	maxTriageSummaryBytes = 8192
	maxTriageAuthorBytes  = 128
	maxTriageCIStateBytes = 64
	maxTriageLabels       = 20
	maxTriageLabelBytes   = 64
)

var (
	// ErrSourceNotFound indicates that a project source does not exist.
	ErrSourceNotFound = errors.New("project source not found")
	// ErrSourceLimitExceeded indicates that a project already has the maximum number of sources.
	ErrSourceLimitExceeded = fmt.Errorf("project already has the maximum of %d external sources", MaxProjectSources)
	// ErrTriageItemNotFound indicates that a triage item does not exist.
	ErrTriageItemNotFound = errors.New("triage item not found")
)

// SourceTwoWay configures automatic write-back actions when a linked task reaches
// Done or Delivered.
type SourceTwoWay struct {
	CommentOnDone      bool `json:"comment_on_done,omitempty"`
	CloseIssueOnDone   bool `json:"close_issue_on_done,omitempty"`
	CommentOnDelivered bool `json:"comment_on_delivered,omitempty"`
}

// SourceCursor stores per-source polling state independently of ProjectSource
// configuration revisions and Charter revisions so background polling never
// conflicts with user edits.
type SourceCursor struct {
	Page                string `json:"page,omitempty"`
	PullsPage           string `json:"pulls_page,omitempty"`
	ActionsPage         string `json:"actions_page,omitempty"`
	UpdatedSince        string `json:"updated_since,omitempty"`
	ETag                string `json:"etag,omitempty"`
	ActionsETag         string `json:"actions_etag,omitempty"`
	PullsETag           string `json:"pulls_etag,omitempty"`
	LastModified        string `json:"last_modified,omitempty"`
	PullsLastModified   string `json:"pulls_last_modified,omitempty"`
	ActionsLastModified string `json:"actions_last_modified,omitempty"`
	LastPolledAt        int64  `json:"last_polled_at,omitempty"`
	LastError           string `json:"last_error,omitempty"`
}

const maxDismissedTriageRefs = 512

// DismissedTriageRef records a tombstone for a pruned dismissed external
// triage item so subsequent unchanged polls do not resurrect it.
type DismissedTriageRef struct {
	Project  protocol.ProjectID `json:"project,omitzero"`
	RefKey   string             `json:"ref_key"`
	Revision string             `json:"revision,omitempty"`
	At       int64              `json:"at"`
}

// ProjectSource binds one external feed to a Work project. Polled sources use
// a connector account. Push sources retain their own authenticated binding.
type ProjectSource struct {
	Mode         string `json:"mode,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	// AdditionalProjects extends the execution scope without duplicating polls or cursors.
	AdditionalProjects []protocol.ProjectID `json:"additional_projects,omitempty"`
	// SubscriptionContact identifies the team or Bot responsible for incoming feedback.
	SubscriptionContact string                      `json:"subscription_contact,omitempty"`
	ID                  string                      `json:"id"`
	Project             protocol.ProjectID          `json:"project,omitzero"`
	Revision            uint64                      `json:"revision"`
	Kind                SourceKind                  `json:"kind"`
	Name                string                      `json:"name,omitempty"`
	Account             protocol.ConnectorAccountID `json:"account,omitzero"`
	Enabled             bool                        `json:"enabled"`
	Driver              string                      `json:"driver,omitempty"`
	ConfiguredSecrets   []string                    `json:"configured_secrets,omitempty"`
	PackageID           string                      `json:"package_id,omitempty"`
	Target              string                      `json:"target,omitempty"`
	TargetRecipient     string                      `json:"target_recipient,omitempty"`
	AllowOwnerCommands  bool                        `json:"allow_owner_commands,omitempty"`
	OwnerExternalID     string                      `json:"owner_external_id,omitempty"`
	ExternalMembers     []ExternalMember            `json:"external_members,omitempty"`
	GitLabProjectPath   string                      `json:"gitlab_project_path,omitempty"`
	LinearTeamKey       string                      `json:"linear_team_key,omitempty"`
	LinearStates        []string                    `json:"linear_states,omitempty"`
	JiraProjectKey      string                      `json:"jira_project_key,omitempty"`
	JiraJQL             string                      `json:"jira_jql,omitempty"`
	Table               string                      `json:"table,omitempty"`
	ResultField         string                      `json:"result_field,omitempty"`
	FeedURL             string                      `json:"feed_url,omitempty"`
	Config              map[string]string           `json:"config,omitempty"`
	FeishuAppID         string                      `json:"feishu_app_id,omitempty"`
	FeishuOwner         string                      `json:"feishu_owner,omitempty"`
	Binding             string                      `json:"binding,omitempty"`
	Owner               string                      `json:"owner,omitempty"`
	Repo                string                      `json:"repo,omitempty"`
	Branch              string                      `json:"branch,omitempty"`
	IncludeIssues       bool                        `json:"include_issues,omitempty"`
	IncludePRs          bool                        `json:"include_prs,omitempty"`
	IncludeCI           bool                        `json:"include_ci,omitempty"`
	Labels              []string                    `json:"labels,omitempty"`
	SentryOrg           string                      `json:"sentry_org,omitempty"`
	SentryProject       string                      `json:"sentry_project,omitempty"`
	SentryQuery         string                      `json:"sentry_query,omitempty"`
	TwoWay              SourceTwoWay                `json:"two_way,omitzero"`
	Cursor              SourceCursor                `json:"cursor,omitzero"`
	CreatedAt           int64                       `json:"created_at,omitempty"`
	UpdatedAt           int64                       `json:"updated_at,omitempty"`

	// UnconfirmedWrites records original targets that need inspection independently of polling.
	UnconfirmedWrites map[string]string `json:"unconfirmed_writes,omitempty"`
}

// TriageItem represents a polled external item (GitHub issue/PR/CI failure or
// Sentry issue) awaiting owner or lead triage before becoming a board card.
type TriageItem struct {
	SubscriptionContact string               `json:"subscription_contact,omitempty"`
	ID                  uint64               `json:"id"`
	Key                 string               `json:"key"`
	Project             protocol.ProjectID   `json:"project,omitzero"`
	SourceID            string               `json:"source_id"`
	Ref                 protocol.ExternalRef `json:"ref"`
	Title               string               `json:"title"`
	Summary             string               `json:"summary,omitempty"`
	Author              string               `json:"author,omitempty"`
	Labels              []string             `json:"labels,omitempty"`
	Status              string               `json:"status"`
	CIState             string               `json:"ci_state,omitempty"`
	CardID              uint64               `json:"card_id,omitempty"`
	CardIDs             []uint64             `json:"card_ids,omitempty"`
	FirstSeenAt         int64                `json:"first_seen_at"`
	UpdatedAt           int64                `json:"updated_at"`
	UpdatedSeq          uint64               `json:"updated_seq,omitempty"`
}

// ExternalRefKey returns the canonical deduplication key "<provider>:<kind>:<id>".
func ExternalRefKey(ref protocol.ExternalRef) string {
	return ref.Provider + ":" + ref.Kind + ":" + ref.ID
}

func externalRefMatchKey(ref protocol.ExternalRef) string {
	if ref.Provider == "github" {
		return strings.ToLower(ExternalRefKey(ref))
	}
	return ExternalRefKey(ref)
}

func validTriageStatus(status string) bool {
	return status == TriageOpen || status == TriagePromoted || status == TriageDismissed
}

func validPathSegmentToken(s string, maxBytes int) bool {
	if s == "" || len(s) > maxBytes || strings.TrimSpace(s) != s {
		return false
	}
	if s == "." || s == ".." || strings.Contains(s, "..") {
		return false
	}
	if strings.ContainsAny(s, "/\\?#% \t\r\n") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func validSourceID(id string) bool {
	return id != "" && len(id) <= maxSourceIDBytes && strings.TrimSpace(id) == id &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func normalizeLabels(raw []string, maxCount, maxBytes int, truncate bool) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, min(len(raw), maxCount))
	for _, entry := range raw {
		clean := sanitizeSingleLine(entry)
		if clean == "" {
			continue
		}
		if len(clean) > maxBytes {
			clean = TruncateUTF8Bytes(clean, maxBytes)
		}
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		if len(out) >= maxCount {
			if truncate {
				break
			}
			return nil, fmt.Errorf("too many labels (max %d)", maxCount)
		}
		seen[key] = true
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func sanitizeSourceCursor(c SourceCursor) SourceCursor {
	c.UpdatedSince = TruncateUTF8Bytes(sanitizeSingleLine(c.UpdatedSince), maxSourceCursorBytes)
	c.ETag = TruncateUTF8Bytes(sanitizeSingleLine(c.ETag), maxSourceCursorBytes)
	c.ActionsETag = TruncateUTF8Bytes(sanitizeSingleLine(c.ActionsETag), maxSourceCursorBytes)
	for _, field := range []*string{&c.PullsETag, &c.LastModified, &c.PullsLastModified, &c.ActionsLastModified} {
		*field = TruncateUTF8Bytes(sanitizeSingleLine(*field), maxSourceCursorBytes)
	}
	for _, page := range []*string{&c.Page, &c.PullsPage, &c.ActionsPage} {
		if len(*page) > MaxSourcePageBytes || strings.ContainsFunc(*page, unicode.IsControl) {
			*page = ""
		}
	}
	c.LastError = TruncateUTF8Bytes(sanitizeSingleLine(c.LastError), maxSourceErrorBytes)
	if c.LastPolledAt < 0 {
		c.LastPolledAt = 0
	}
	return c
}

func cloneProjectSource(src ProjectSource) ProjectSource {
	src.AdditionalProjects = slices.Clone(src.AdditionalProjects)
	src.Labels = slices.Clone(src.Labels)
	src.LinearStates = slices.Clone(src.LinearStates)
	src.ExternalMembers = slices.Clone(src.ExternalMembers)
	src.ConfiguredSecrets = slices.Clone(src.ConfiguredSecrets)
	src.Config = maps.Clone(src.Config)
	src.UnconfirmedWrites = maps.Clone(src.UnconfirmedWrites)
	return src
}

func cloneTriageItem(it TriageItem) TriageItem {
	it.Labels = slices.Clone(it.Labels)
	it.CardIDs = slices.Clone(it.CardIDs)
	return it
}

func normalizeSourceConfig(raw map[string]string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > 16 {
		return nil, errors.New("too many source configuration fields (max 16)")
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || len(key) > 64 || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789_.-") != "" {
			return nil, fmt.Errorf("invalid source configuration key %q", k)
		}
		if len(val) > 512 || strings.ContainsFunc(val, unicode.IsControl) {
			return nil, fmt.Errorf("invalid source configuration value for %q", key)
		}
		if val != "" {
			out[key] = val
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func validSourceRecipient(recipient string) bool {
	if recipient == "" {
		return true
	}
	return (strings.HasPrefix(recipient, "role:") || strings.HasPrefix(recipient, "team:")) && validOwner(recipient)
}

// TaskSource excludes conversational bindings, even for packages supporting both APIs.
func (src ProjectSource) TaskSource() bool {
	return src.Kind.Polled() || src.Kind == SourceKindWebhook || src.Kind == SourceKindPlugin && src.TargetRecipient == "" && !src.AllowOwnerCommands && src.OwnerExternalID == "" && len(src.ExternalMembers) == 0
}

func (src ProjectSource) WorkspaceSource() bool {
	return src.Project == (protocol.ProjectID{}) && src.TaskSource() && currentContactLead(src.SubscriptionContact)
}

func (src ProjectSource) ExecutionProjects() []protocol.ProjectID {
	if src.Project == (protocol.ProjectID{}) {
		return slices.Clone(src.AdditionalProjects)
	}
	return append([]protocol.ProjectID{src.Project}, src.AdditionalProjects...)
}

func validProjectSet(ids []protocol.ProjectID) bool {
	seen := map[protocol.ProjectID]bool{}
	for _, id := range ids {
		if id == (protocol.ProjectID{}) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return len(ids) > 0
}

const (
	SourceCollect = "collect"
	SourceSmart   = "smart"
	SourceAuto    = "auto"
)

func normalizeProjectSourceDraft(draft ProjectSource) (ProjectSource, error) {
	draft.SubscriptionContact = strings.TrimSpace(draft.SubscriptionContact)
	draft.Instructions = strings.TrimSpace(draft.Instructions)
	if len(draft.Instructions) > 2048 || (draft.Mode != "" || draft.Instructions != "") && draft.SubscriptionContact == "" {
		return ProjectSource{}, errors.New("invalid source routing settings")
	}
	switch draft.Mode {
	case "", SourceCollect, SourceSmart:
	case SourceAuto:
		if len(draft.ExecutionProjects()) != 1 {
			return ProjectSource{}, errors.New("automatic dispatch requires a single project")
		}
	default:
		return ProjectSource{}, errors.New("invalid source routing mode")
	}
	if len(draft.AdditionalProjects) > 0 && (!draft.TaskSource() || !validProjectSet(draft.ExecutionProjects())) {
		return ProjectSource{}, errors.New("invalid source project scope")
	}
	draft.AdditionalProjects = slices.Clone(draft.AdditionalProjects)
	if draft.SubscriptionContact != "" && (!draft.TaskSource() || !currentContactLead(draft.SubscriptionContact)) {
		return ProjectSource{}, errors.New("invalid subscription contact")
	}
	draft.ConfiguredSecrets = nil
	if draft.Kind != SourceKindChannel {
		draft.Driver = ""
	}
	draft.Name = strings.TrimSpace(draft.Name)
	if len(draft.Name) > maxSourceTokenBytes || strings.ContainsFunc(draft.Name, unicode.IsControl) {
		return ProjectSource{}, errors.New("invalid source name")
	}
	draft.TargetRecipient = strings.TrimSpace(draft.TargetRecipient)
	draft.OwnerExternalID = strings.TrimSpace(draft.OwnerExternalID)
	if !draft.Kind.valid() {
		return ProjectSource{}, fmt.Errorf("invalid source kind %q", draft.Kind)
	}
	if draft.Project == (protocol.ProjectID{}) && !draft.WorkspaceSource() && !(draft.Kind.Channel() && draft.TargetRecipient != "") {
		return ProjectSource{}, errors.New("source project is required")
	}
	if draft.Kind.ConnectorKind() != "" && draft.Account == (protocol.ConnectorAccountID{}) {
		return ProjectSource{}, errors.New("source connector account is required")
	}
	draft.ID = strings.TrimSpace(draft.ID)
	if draft.ID != "" && !validSourceID(draft.ID) {
		return ProjectSource{}, errors.New("invalid project source ID")
	}

	if draft.Kind.Polled() {
		draft.PackageID, draft.Target, draft.FeishuAppID, draft.FeishuOwner, draft.Binding = "", "", "", "", ""
		draft.TargetRecipient, draft.AllowOwnerCommands, draft.OwnerExternalID, draft.Config = "", false, "", nil
	}
	if err := normalizeFeedbackFields(&draft); err != nil {
		return ProjectSource{}, err
	}
	switch draft.Kind {
	case SourceKindGitHubRepo, SourceKindGiteeRepo, SourceKindGiteaRepo, SourceKindBitbucketRepo:
		draft.Owner = strings.TrimSpace(draft.Owner)
		draft.Repo = strings.TrimSpace(draft.Repo)
		if !validPathSegmentToken(draft.Owner, maxSourceTokenBytes) {
			return ProjectSource{}, errors.New("valid repository owner is required")
		}
		if !validPathSegmentToken(draft.Repo, maxSourceTokenBytes) {
			return ProjectSource{}, errors.New("valid repository name is required")
		}
		draft.Branch = strings.TrimSpace(draft.Branch)
		if draft.Branch != "" {
			if len(draft.Branch) > maxSourceBranchBytes || strings.ContainsFunc(draft.Branch, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
				return ProjectSource{}, errors.New("invalid repository branch name")
			}
		}
		labels, err := normalizeLabels(draft.Labels, maxSourceLabels, maxSourceLabelBytes, false)
		if err != nil {
			return ProjectSource{}, err
		}
		draft.Labels = labels
		draft.SentryOrg = ""
		draft.SentryProject = ""
		draft.SentryQuery = ""

	case SourceKindSentryProject:
		draft.SentryOrg = strings.TrimSpace(draft.SentryOrg)
		draft.SentryProject = strings.TrimSpace(draft.SentryProject)
		if !validPathSegmentToken(draft.SentryOrg, maxSourceTokenBytes) {
			return ProjectSource{}, errors.New("valid Sentry organization slug is required")
		}
		if !validPathSegmentToken(draft.SentryProject, maxSourceTokenBytes) {
			return ProjectSource{}, errors.New("valid Sentry project slug is required")
		}
		draft.SentryQuery = sanitizeSingleLine(draft.SentryQuery)
		if len(draft.SentryQuery) > maxSourceQueryBytes {
			return ProjectSource{}, fmt.Errorf("Sentry query exceeds %d bytes", maxSourceQueryBytes)
		}
		draft.Owner = ""
		draft.Repo = ""
		draft.Branch = ""
		draft.IncludeIssues = false
		draft.IncludePRs = false
		draft.IncludeCI = false
		draft.Labels = nil
	case SourceKindWebhook, SourceKindPlugin, SourceKindChannel, SourceKindFeishu:
		if err := validatePushBinding(draft); err != nil {
			return ProjectSource{}, err
		}
		if draft.Kind.Channel() {
			draft.FeishuAppID, draft.FeishuOwner = "", ""
			if !validSourceRecipient(draft.TargetRecipient) {
				return ProjectSource{}, errors.New("invalid target Bot or group for source")
			}
			if draft.AllowOwnerCommands && draft.OwnerExternalID == "" && !slices.ContainsFunc(draft.ExternalMembers, func(m ExternalMember) bool { return m.Role == ExternalMemberOwner }) {
				return ProjectSource{}, errors.New("owner external ID is required when owner commands are enabled")
			}
			if draft.OwnerExternalID != "" && !validSourceValue(draft.OwnerExternalID, 128) {
				return ProjectSource{}, errors.New("invalid owner external ID")
			}
			cfg, err := normalizeSourceConfig(draft.Config)
			if err != nil {
				return ProjectSource{}, err
			}
			draft.Config = cfg
		} else {
			draft.PackageID = ""
			draft.TargetRecipient, draft.AllowOwnerCommands, draft.OwnerExternalID, draft.Config = "", false, "", nil
			draft.TwoWay = SourceTwoWay{}
		}
		draft.Account = protocol.ConnectorAccountID{}
		draft.Owner, draft.Repo, draft.Branch, draft.SentryOrg, draft.SentryProject, draft.SentryQuery = "", "", "", "", "", ""
		draft.Labels = nil
		draft.IncludeIssues, draft.IncludePRs, draft.IncludeCI = false, false, false
	}

	draft.Cursor = sanitizeSourceCursor(draft.Cursor)
	return draft, nil
}

func validateStoredProjectSource(src ProjectSource) error {
	if len(src.AdditionalProjects) > 0 && (!src.TaskSource() || !validProjectSet(src.ExecutionProjects())) {
		return errors.New("invalid source project scope")
	}
	projectMissing := src.Project == (protocol.ProjectID{}) && !src.WorkspaceSource() && !(src.Kind.Channel() && src.TargetRecipient != "")
	if !validSourceID(src.ID) || projectMissing || src.Revision == 0 || !src.Kind.valid() || src.Kind.ConnectorKind() != "" && src.Account == (protocol.ConnectorAccountID{}) {
		return errors.New("invalid project source")
	}
	if len(src.Name) > maxSourceTokenBytes || strings.ContainsFunc(src.Name, unicode.IsControl) {
		return errors.New("invalid project source name")
	}
	switch src.Kind {
	case SourceKindWebhook, SourceKindPlugin, SourceKindChannel, SourceKindFeishu:
		if src.Binding == "" {
			return errors.New("missing push source binding")
		}
		if err := validatePushBinding(src); err != nil {
			return err
		}
		if err := validateExternalMembers(src); err != nil {
			return err
		}
	case SourceKindGitHubRepo:
		if !validPathSegmentToken(src.Owner, maxSourceTokenBytes) || !validPathSegmentToken(src.Repo, maxSourceTokenBytes) {
			return errors.New("invalid GitHub project source")
		}
		if len(src.Branch) > maxSourceBranchBytes || strings.ContainsFunc(src.Branch, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
			return errors.New("invalid GitHub project source branch")
		}
		if len(src.Labels) > maxSourceLabels {
			return errors.New("invalid GitHub project source labels")
		}
		for _, lbl := range src.Labels {
			if lbl == "" || len(lbl) > maxSourceLabelBytes || strings.ContainsFunc(lbl, unicode.IsControl) {
				return errors.New("invalid GitHub project source label")
			}
		}
	case SourceKindSentryProject:
		if !validPathSegmentToken(src.SentryOrg, maxSourceTokenBytes) || !validPathSegmentToken(src.SentryProject, maxSourceTokenBytes) {
			return errors.New("invalid Sentry project source")
		}
		if len(src.SentryQuery) > maxSourceQueryBytes || strings.ContainsFunc(src.SentryQuery, unicode.IsControl) {
			return errors.New("invalid Sentry project source query")
		}
	default:
		if _, err := normalizeProjectSourceDraft(src); err != nil {
			return err
		}
	}
	if len(src.Cursor.Page) > MaxSourcePageBytes || len(src.Cursor.PullsPage) > MaxSourcePageBytes || len(src.Cursor.ActionsPage) > MaxSourcePageBytes ||
		len(src.Cursor.UpdatedSince) > maxSourceCursorBytes || len(src.Cursor.ETag) > maxSourceCursorBytes ||
		len(src.Cursor.PullsETag) > maxSourceCursorBytes || len(src.Cursor.ActionsETag) > maxSourceCursorBytes ||
		len(src.Cursor.LastModified) > maxSourceCursorBytes || len(src.Cursor.PullsLastModified) > maxSourceCursorBytes ||
		len(src.Cursor.ActionsLastModified) > maxSourceCursorBytes || len(src.Cursor.LastError) > maxSourceErrorBytes ||
		src.Cursor.LastPolledAt < 0 {
		return errors.New("invalid project source cursor")
	}
	return nil
}

func validateStoredTriageItem(it TriageItem) error {
	if it.ID == 0 || it.Project == (protocol.ProjectID{}) && it.SourceID == "" || !validTriageStatus(it.Status) {
		return errors.New("invalid triage item")
	}
	if err := it.Ref.Validate(); err != nil {
		return fmt.Errorf("invalid triage item external ref: %w", err)
	}
	if it.Key == "" || len(it.Key) > maxTriageKeyBytes || it.Key != ExternalRefKey(it.Ref) {
		return errors.New("invalid triage item key")
	}
	if strings.TrimSpace(it.Title) == "" || len(it.Title) > maxTriageTitleBytes || len(it.Summary) > maxTriageSummaryBytes ||
		len(it.Author) > maxTriageAuthorBytes || len(it.CIState) > maxTriageCIStateBytes {
		return errors.New("invalid triage item metadata")
	}
	if len(it.Labels) > maxTriageLabels {
		return errors.New("invalid triage item labels")
	}
	for _, lbl := range it.Labels {
		if lbl == "" || len(lbl) > maxTriageLabelBytes || strings.ContainsFunc(lbl, unicode.IsControl) {
			return errors.New("invalid triage item label")
		}
	}
	return nil
}

func (data *storeData) validateP3() (bool, error) {
	dropped := false
	seenSources := make(map[string]bool, len(data.Sources))
	sourcesPerScope := make(map[string]int)
	keptSources := data.Sources[:0]
	for _, src := range data.Sources {
		if seenSources[src.ID] {
			sdklogging.Warn("tasks", "drop_duplicate_source", sdklogging.Reason("duplicate"))
			dropped = true
			continue
		}
		if err := validateStoredProjectSource(src); err != nil {
			sdklogging.Warn("tasks", "drop_invalid_source", sdklogging.ErrorDetail(err))
			dropped = true
			continue
		}
		if sourcesPerScope[src.budgetScope()] >= MaxProjectSources {
			sdklogging.Warn("tasks", "drop_source_over_limit", sdklogging.Reason("over_limit"))
			dropped = true
			continue
		}
		seenSources[src.ID] = true
		sourcesPerScope[src.budgetScope()]++
		keptSources = append(keptSources, src)
	}
	data.Sources = keptSources

	type triageKey struct {
		project protocol.ProjectID
		key     string
	}
	var maxTriageID, maxTriageSeq uint64
	seenTriageID := make(map[uint64]bool, len(data.TriageItems))
	seenTriageKey := make(map[triageKey]bool, len(data.TriageItems))
	keptTriage := data.TriageItems[:0]
	for _, it := range data.TriageItems {
		if seenTriageID[it.ID] {
			sdklogging.Warn("tasks", "drop_duplicate_triage_id", sdklogging.Reason("duplicate"))
			dropped = true
			continue
		}
		if err := validateStoredTriageItem(it); err != nil {
			sdklogging.Warn("tasks", "drop_invalid_triage_item", sdklogging.ErrorDetail(err))
			dropped = true
			continue
		}
		k := triageKey{project: it.Project, key: externalRefMatchKey(it.Ref)}
		if seenTriageKey[k] {
			sdklogging.Warn("tasks", "drop_duplicate_triage_key", sdklogging.Reason("duplicate"))
			dropped = true
			continue
		}
		seenTriageID[it.ID] = true
		seenTriageKey[k] = true
		if it.ID > maxTriageID {
			maxTriageID = it.ID
		}
		if it.UpdatedSeq > maxTriageSeq {
			maxTriageSeq = it.UpdatedSeq
		}
		keptTriage = append(keptTriage, it)
	}
	data.TriageItems = keptTriage
	data.restoreSourceInboxLinks()
	if data.NextTriageID != 0 && data.NextTriageID <= maxTriageID {
		sdklogging.Warn("tasks", "repair_triage_counter", sdklogging.Reason("counter_below_max"))
		data.NextTriageID = maxTriageID + 1
	}
	if data.NextTriageSeq != 0 && data.NextTriageSeq <= maxTriageSeq {
		data.NextTriageSeq = maxTriageSeq + 1
	} else if data.NextTriageSeq == 0 && maxTriageSeq > 0 {
		data.NextTriageSeq = maxTriageSeq + 1
	}
	if len(data.DismissedTriageRefs) > 0 {
		seenTomb := make(map[triageKey]bool, len(data.DismissedTriageRefs))
		keptTomb := data.DismissedTriageRefs[:0]
		for _, tb := range data.DismissedTriageRefs {
			if tb.RefKey == "" || len(tb.RefKey) > maxTriageKeyBytes || len(tb.Revision) > maxSourceCursorBytes || tb.At < 0 {
				dropped = true
				continue
			}
			k := triageKey{project: tb.Project, key: tb.RefKey}
			if seenTomb[k] {
				dropped = true
				continue
			}
			seenTomb[k] = true
			keptTomb = append(keptTomb, tb)
		}
		if len(keptTomb) > maxDismissedTriageRefs {
			keptTomb = append([]DismissedTriageRef(nil), keptTomb[len(keptTomb)-maxDismissedTriageRefs:]...)
		}
		data.DismissedTriageRefs = keptTomb
	}
	return dropped, nil
}

func (data *storeData) allocTriageID() (uint64, error) {
	return allocNextID(&data.NextTriageID, data.TriageItems, func(it TriageItem) uint64 { return it.ID }, "triage item ID space exhausted")
}

func (data *storeData) sourceIndex(project protocol.ProjectID, id string) int {
	return slices.IndexFunc(data.Sources, func(s ProjectSource) bool {
		return s.Project == project && s.ID == id
	})
}

func sameNormalizedLabels(a, b []string) bool {
	norm := func(in []string) []string {
		if len(in) == 0 {
			return nil
		}
		out := make([]string, 0, len(in))
		for _, v := range in {
			if clean := strings.ToLower(strings.TrimSpace(v)); clean != "" {
				out = append(out, clean)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(norm(a), norm(b))
}

func sourceTargetChanged(a, b ProjectSource) bool {
	if a.Kind != b.Kind || a.Account != b.Account {
		return true
	}
	switch a.Kind {
	case SourceKindGitHubRepo, SourceKindGiteeRepo, SourceKindGiteaRepo, SourceKindBitbucketRepo, SourceKindGitLabProject:
		return a.GitLabProjectPath != b.GitLabProjectPath || !strings.EqualFold(a.Owner, b.Owner) ||
			!strings.EqualFold(a.Repo, b.Repo) ||
			a.Branch != b.Branch ||
			a.IncludeIssues != b.IncludeIssues ||
			a.IncludePRs != b.IncludePRs ||
			a.IncludeCI != b.IncludeCI ||
			!sameNormalizedLabels(a.Labels, b.Labels)
	case SourceKindJiraProject:
		return a.JiraProjectKey != b.JiraProjectKey || a.JiraJQL != b.JiraJQL
	case SourceKindLinearTeam:
		return a.LinearTeamKey != b.LinearTeamKey || !slices.Equal(a.LinearStates, b.LinearStates)
	case SourceKindTencentDocs, SourceKindDingTable, SourceKindWeComTable, SourceKindBitable:
		return a.Table != b.Table
	case SourceKindRSSFeed:
		return a.FeedURL != b.FeedURL
	case SourceKindWebhook, SourceKindFeishu, SourceKindChannel, SourceKindPlugin:
		return a.Binding != b.Binding
	case SourceKindSentryProject:
		return !strings.EqualFold(a.SentryOrg, b.SentryOrg) ||
			!strings.EqualFold(a.SentryProject, b.SentryProject) ||
			a.SentryQuery != b.SentryQuery
	default:
		return true
	}
}

// ListProjectSources returns configured external sources for project (or all
// projects when project is zero).
func (s *Store) ListProjectSources(project protocol.ProjectID) ([]ProjectSource, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	out := make([]ProjectSource, 0, len(data.Sources))
	for _, src := range data.Sources {
		if project != (protocol.ProjectID{}) && src.Project != project {
			continue
		}
		out = append(out, cloneProjectSource(src))
	}
	return out, nil
}

// ReadSourceByID returns one configured source by ID regardless of project scope.
func (s *Store) ReadSourceByID(id string) (ProjectSource, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ProjectSource{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return ProjectSource{}, false, err
	}
	for _, src := range data.Sources {
		if src.ID == id {
			return cloneProjectSource(src), true, nil
		}
	}
	return ProjectSource{}, false, nil
}

// ListContactSources returns configured plugin channel sources targeting recipient
// ("role:<id>" or "team:<id>").
func (s *Store) ListContactSources(recipient string) ([]ProjectSource, error) {
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		return nil, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	var out []ProjectSource
	for _, src := range data.Sources {
		if src.TargetRecipient == recipient {
			out = append(out, cloneProjectSource(src))
		}
	}
	return out, nil
}

// ReadProjectSource returns one configured source by project and ID.
func (s *Store) ReadProjectSource(project protocol.ProjectID, id string) (ProjectSource, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ProjectSource{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return ProjectSource{}, false, err
	}
	idx := data.sourceIndex(project, id)
	if idx < 0 {
		return ProjectSource{}, false, nil
	}
	return cloneProjectSource(data.Sources[idx]), true, nil
}

// Projectless channels consume their own group's budget.
func (s ProjectSource) budgetScope() string {
	if s.Project == (protocol.ProjectID{}) {
		if s.WorkspaceSource() {
			return "workspace:" + s.SubscriptionContact
		}
		return s.TargetRecipient
	}
	return s.Project.String()
}

// SaveProjectSource creates (expectedRevision == 0) or updates
// (expectedRevision > 0) a project external source with revision checking.
// Updating configuration preserves existing poll cursors unless the target
// coordinates/filters changed.
func (s *Store) SaveProjectSource(draft ProjectSource, expectedRevision uint64) (ProjectSource, error) {
	normalized, err := normalizeProjectSourceDraft(draft)
	if err != nil {
		return ProjectSource{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return ProjectSource{}, err
	}
	now := time.Now().UnixMilli()

	if normalized.Kind == SourceKindChannel {
		for _, other := range data.Sources {
			if other.ID == normalized.ID || other.Kind != SourceKindChannel || other.IMAccountKey() != normalized.IMAccountKey() {
				continue
			}
			if other.Target == normalized.Target {
				return ProjectSource{}, errors.New("this bot already has a binding for the external target")
			}
			if other.Enabled && normalized.Enabled && !maps.Equal(other.Config, normalized.Config) {
				return ProjectSource{}, errors.New("bindings of one bot must use the same credentials")
			}
		}
	}
	if normalized.Kind == SourceKindFeishu {
		for _, other := range data.Sources {
			if other.ID != normalized.ID && other.Kind == normalized.Kind && other.FeishuAppID == normalized.FeishuAppID && other.Target == normalized.Target {
				return ProjectSource{}, errors.New("Feishu group already has a project binding")
			}
		}
	}
	if expectedRevision == 0 {
		if !normalized.Kind.Polled() {
			normalized.Binding = protocol.NewRequestID().String()
		}
		count := 0
		for _, existing := range data.Sources {
			if existing.budgetScope() == normalized.budgetScope() {
				count++
			}
			if normalized.ID != "" && existing.ID == normalized.ID {
				return ProjectSource{}, ErrRevisionConflict
			}
		}
		if count >= MaxProjectSources {
			return ProjectSource{}, ErrSourceLimitExceeded
		}
		if normalized.ID == "" {
			normalized.ID = protocol.NewRequestID().String()
		}
		normalized.Revision = 1
		normalized.Cursor = SourceCursor{}
		normalized.UnconfirmedWrites = nil
		normalized.CreatedAt = now
		normalized.UpdatedAt = now
		data.Sources = append(data.Sources, normalized)
		if err := s.save(data); err != nil {
			return ProjectSource{}, err
		}
		return cloneProjectSource(normalized), nil
	}

	if normalized.ID == "" {
		return ProjectSource{}, errors.New("source ID is required to update")
	}
	idx := slices.IndexFunc(data.Sources, func(src ProjectSource) bool { return src.ID == normalized.ID })
	if idx < 0 {
		return ProjectSource{}, ErrSourceNotFound
	}
	existing := data.Sources[idx]
	if existing.Revision != expectedRevision {
		return ProjectSource{}, ErrRevisionConflict
	}
	if existing.Revision == math.MaxUint64 {
		return ProjectSource{}, errors.New("project source revision exhausted")
	}

	next := normalized
	if existing.SubscriptionContact != "" && next.TaskSource() {
		if next.SubscriptionContact != "" && existing.SubscriptionContact != next.SubscriptionContact {
			return ProjectSource{}, errors.New("subscription belongs to another contact")
		}
		next.SubscriptionContact = existing.SubscriptionContact
	}
	next.UnconfirmedWrites = existing.UnconfirmedWrites
	next.Binding = existing.Binding
	editingChannel := existing.Kind.Channel() && next.Kind.Channel() && strings.HasPrefix(existing.TargetRecipient, "team:") && next.TargetRecipient == existing.TargetRecipient
	if next.Project != existing.Project {
		if !editingChannel {
			return ProjectSource{}, ErrSourceNotFound
		}
		count := 0
		for _, src := range data.Sources {
			if src.budgetScope() == next.budgetScope() {
				count++
			}
		}
		if count >= MaxProjectSources {
			return ProjectSource{}, ErrSourceLimitExceeded
		}
	}
	bindingChanged := next.Kind != existing.Kind || next.Driver != existing.Driver || (next.Kind == SourceKindChannel && existing.IMAccountKey() != next.IMAccountKey()) || next.PackageID != existing.PackageID || next.Target != existing.Target || next.FeishuAppID != existing.FeishuAppID
	if !editingChannel && (!existing.Kind.Polled() || !next.Kind.Polled()) && bindingChanged {
		return ProjectSource{}, errors.New("create a new source to change this binding")
	}
	if existing.Kind.Channel() && (bindingChanged || next.Project != existing.Project || existing.TargetRecipient != next.TargetRecipient || existing.OwnerExternalID != next.OwnerExternalID) {
		next.Binding = protocol.NewRequestID().String()
	}
	next.Revision = existing.Revision + 1
	next.CreatedAt = existing.CreatedAt
	if next.CreatedAt == 0 {
		next.CreatedAt = now
	}
	next.UpdatedAt = max(existing.UpdatedAt, now)
	if sourceTargetChanged(existing, next) {
		next.Cursor = SourceCursor{}
	} else {
		next.Cursor = existing.Cursor
	}
	data.Sources[idx] = next
	if err := s.save(data); err != nil {
		return ProjectSource{}, err
	}
	return cloneProjectSource(next), nil
}

// UpdateProjectSourceCursor persists updated polling cursor metadata without
// advancing the source's configuration revision, so polling
// never conflicts with user edits.
func (s *Store) UpdateProjectSourceCursor(project protocol.ProjectID, id string, cursor SourceCursor) (ProjectSource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ProjectSource{}, ErrSourceNotFound
	}
	cursor = sanitizeSourceCursor(cursor)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return ProjectSource{}, err
	}
	idx := data.sourceIndex(project, id)
	if idx < 0 {
		return ProjectSource{}, ErrSourceNotFound
	}
	if data.Sources[idx].Cursor == cursor {
		return cloneProjectSource(data.Sources[idx]), nil
	}
	data.Sources[idx].Cursor = cursor
	if err := s.save(data); err != nil {
		return ProjectSource{}, err
	}
	return cloneProjectSource(data.Sources[idx]), nil
}

// ApplyProjectSourcePollCursor atomically persists cursor metadata produced by
// polling polled, skipping the write (returning applied=false) if the source's
// target coordinates or filters changed concurrently while the poll was in
// flight, or if a newer poll has already committed fresher timestamps/cursors.
func (s *Store) ApplyProjectSourcePollCursor(polled ProjectSource, cursor SourceCursor) (ProjectSource, bool, error) {
	id := strings.TrimSpace(polled.ID)
	if id == "" {
		return ProjectSource{}, false, ErrSourceNotFound
	}
	cursor = sanitizeSourceCursor(cursor)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return ProjectSource{}, false, err
	}
	idx := data.sourceIndex(polled.Project, id)
	if idx < 0 {
		return ProjectSource{}, false, ErrSourceNotFound
	}
	if sourceTargetChanged(data.Sources[idx], polled) {
		return cloneProjectSource(data.Sources[idx]), false, nil
	}
	cur := data.Sources[idx].Cursor
	if cur.LastPolledAt > 0 && cursor.LastPolledAt > 0 && cursor.LastPolledAt < cur.LastPolledAt {
		return cloneProjectSource(data.Sources[idx]), false, nil
	}
	merged := cursor
	if cur.LastPolledAt > merged.LastPolledAt {
		merged.LastPolledAt = cur.LastPolledAt
	}
	merged.UpdatedSince = newerRFC3339(cur.UpdatedSince, cursor.UpdatedSince)
	if data.Sources[idx].Cursor == merged {
		return cloneProjectSource(data.Sources[idx]), true, nil
	}
	data.Sources[idx].Cursor = merged
	if err := s.save(data); err != nil {
		return ProjectSource{}, false, err
	}
	return cloneProjectSource(data.Sources[idx]), true, nil
}

func newerRFC3339(a, b string) string {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	switch {
	case errA == nil && errB == nil:
		if ta.After(tb) {
			return a
		}
		return b
	case errB != nil && a != "":
		return a
	default:
		return b
	}
}

// SetProjectSourceError atomically updates only Cursor.LastError under the
// store lock, preserving ETag, ActionsETag, UpdatedSince, and LastPolledAt
// written by concurrent polls or cleared by target edits.
func (s *Store) SetProjectSourceError(project protocol.ProjectID, id, lastError string) (ProjectSource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ProjectSource{}, ErrSourceNotFound
	}
	cleanErr := TruncateUTF8Bytes(sanitizeSingleLine(lastError), maxSourceErrorBytes)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return ProjectSource{}, err
	}
	idx := data.sourceIndex(project, id)
	if idx < 0 {
		return ProjectSource{}, ErrSourceNotFound
	}
	if data.Sources[idx].Cursor.LastError == cleanErr {
		return cloneProjectSource(data.Sources[idx]), nil
	}
	data.Sources[idx].Cursor.LastError = cleanErr
	if err := s.save(data); err != nil {
		return ProjectSource{}, err
	}
	return cloneProjectSource(data.Sources[idx]), nil
}

// DeleteProjectSource removes a project or contact external source when expectedRevision matches.
func (s *Store) DeleteProjectSource(project protocol.ProjectID, id string, expectedRevision uint64) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrSourceNotFound
	}
	if expectedRevision == 0 {
		return ErrRevisionConflict
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	idx := data.sourceIndex(project, id)
	if idx < 0 {
		return ErrSourceNotFound
	}
	if data.Sources[idx].Revision != expectedRevision {
		return ErrRevisionConflict
	}
	if src := data.Sources[idx]; src.TaskSource() {
		contact := src.SubscriptionContact
		if i := data.charterIndex(project); contact == "" && i >= 0 {
			contact = data.Charters[i].Lead
		}
		for i := range data.TriageItems {
			item := &data.TriageItems[i]
			if item.Project == project && item.SourceID == id {
				item.SubscriptionContact = contact
			}
		}
	}
	data.Sources = slices.Delete(data.Sources, idx, idx+1)
	return s.save(data)
}

func sortTriageItems(items []TriageItem) {
	slices.SortStableFunc(items, func(a, b TriageItem) int {
		aOpen := a.Status == TriageOpen
		bOpen := b.Status == TriageOpen
		if aOpen != bOpen {
			if aOpen {
				return -1
			}
			return 1
		}
		if a.UpdatedAt != b.UpdatedAt {
			if a.UpdatedAt > b.UpdatedAt {
				return -1
			}
			return 1
		}
		if a.ID != b.ID {
			if a.ID > b.ID {
				return -1
			}
			return 1
		}
		return 0
	})
}

// MaxOpenTriageSeq returns the highest triage update sequence recorded for project.
func (s *Store) MaxOpenTriageSeq(project protocol.ProjectID) (uint64, error) {
	if project == (protocol.ProjectID{}) {
		return 0, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return 0, err
	}
	return data.maxProjectTriageSeq(project), nil
}

func (data *storeData) maxProjectTriageSeq(project protocol.ProjectID) uint64 {
	var maxSeq uint64
	for _, it := range data.TriageItems {
		if it.Project == project && it.UpdatedSeq > maxSeq {
			maxSeq = it.UpdatedSeq
		}
	}
	return maxSeq
}

// ListTriageItems returns triage items for project (or all projects when
// project is zero), ordered open-first then newest-first.
func (s *Store) ListTriageItems(project protocol.ProjectID, includeClosed bool) ([]TriageItem, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	out := make([]TriageItem, 0, len(data.TriageItems))
	for _, it := range data.TriageItems {
		if project != (protocol.ProjectID{}) && it.Project != project {
			continue
		}
		if !includeClosed && it.Status != TriageOpen {
			continue
		}
		out = append(out, cloneTriageItem(it))
	}
	sortTriageItems(out)
	return out, nil
}

// ReadTriageItem returns a single triage item by ID.
func (s *Store) ReadTriageItem(id uint64) (TriageItem, bool, error) {
	if id == 0 {
		return TriageItem{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return TriageItem{}, false, err
	}
	idx := slices.IndexFunc(data.TriageItems, func(it TriageItem) bool { return it.ID == id })
	if idx < 0 {
		return TriageItem{}, false, nil
	}
	return cloneTriageItem(data.TriageItems[idx]), true, nil
}

func normalizeTriageDraft(project protocol.ProjectID, sourceID string, draft TriageItem, nowMs int64) (TriageItem, error) {
	if project == (protocol.ProjectID{}) && sourceID == "" {
		return TriageItem{}, errors.New("triage project is required")
	}
	if err := draft.Ref.Validate(); err != nil {
		return TriageItem{}, err
	}
	title := TruncateUTF8Bytes(sanitizeSingleLine(draft.Title), maxTriageTitleBytes)
	if title == "" {
		title = TruncateUTF8Bytes(sanitizeSingleLine(draft.Ref.Key), maxTriageTitleBytes)
	}
	if title == "" {
		title = TruncateUTF8Bytes(sanitizeSingleLine(draft.Ref.ID), maxTriageTitleBytes)
	}
	if title == "" {
		return TriageItem{}, errors.New("triage item title is required")
	}
	summary := TruncateUTF8Bytes(strings.TrimSpace(draft.Summary), maxTriageSummaryBytes)
	author := TruncateUTF8Bytes(sanitizeSingleLine(draft.Author), maxTriageAuthorBytes)
	ciState := TruncateUTF8Bytes(sanitizeSingleLine(draft.CIState), maxTriageCIStateBytes)
	labels, _ := normalizeLabels(draft.Labels, maxTriageLabels, maxTriageLabelBytes, true)
	key := ExternalRefKey(draft.Ref)
	if len(key) > maxTriageKeyBytes {
		return TriageItem{}, errors.New("triage item key exceeds limit")
	}
	updatedAt := draft.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = draft.Ref.UpdatedAt
	}
	if updatedAt <= 0 {
		updatedAt = nowMs
	}
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}
	return TriageItem{
		Key:       key,
		Project:   project,
		SourceID:  strings.TrimSpace(sourceID),
		Ref:       draft.Ref,
		Title:     title,
		Summary:   summary,
		Author:    author,
		Labels:    labels,
		Status:    TriageOpen,
		CIState:   ciState,
		UpdatedAt: updatedAt,
	}, nil
}

func (data *storeData) findBoardCardByRef(node protocol.NodeID, project protocol.ProjectID, ref protocol.ExternalRef) (uint64, bool) {
	wantMatch := externalRefMatchKey(ref)
	for _, item := range data.Items {
		if item.Project != project || item.Status == Cancelled {
			continue
		}
		if node != (protocol.NodeID{}) && item.Node != node {
			continue
		}
		for i := 0; i < item.ExternalRefs.Len(); i++ {
			existing := item.ExternalRefs.At(i)
			if externalRefMatchKey(existing) == wantMatch {
				return item.ID, true
			}
			// Match Sentry issues by short key within the same project if one
			// ref used short_id and the other used numeric issue ID.
			if ref.Provider == "sentry" && existing.Provider == "sentry" &&
				ref.Kind == "issue" && existing.Kind == "issue" &&
				ref.Key != "" && strings.EqualFold(existing.Key, ref.Key) {
				return item.ID, true
			}
		}
	}
	return 0, false
}

func (data *storeData) boardCardRefsByProject(node protocol.NodeID, project protocol.ProjectID) map[string]uint64 {
	out := make(map[string]uint64)
	for _, item := range data.Items {
		if item.Project != project || item.Status == Cancelled {
			continue
		}
		if node != (protocol.NodeID{}) && item.Node != node {
			continue
		}
		for i := 0; i < item.ExternalRefs.Len(); i++ {
			mk := externalRefMatchKey(item.ExternalRefs.At(i))
			if _, exists := out[mk]; !exists {
				out[mk] = item.ID
			}
		}
	}
	return out
}

func (data *storeData) recordDismissedTriageRef(project protocol.ProjectID, it TriageItem, at int64) {
	key := externalRefMatchKey(it.Ref)
	if key == "" {
		return
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	for i := range data.DismissedTriageRefs {
		tb := &data.DismissedTriageRefs[i]
		if tb.Project == project && tb.RefKey == key {
			tb.Revision = TruncateUTF8Bytes(sanitizeSingleLine(it.Ref.Revision), maxSourceCursorBytes)
			tb.At = max(tb.At, at)
			return
		}
	}
	data.DismissedTriageRefs = append(data.DismissedTriageRefs, DismissedTriageRef{
		Project:  project,
		RefKey:   key,
		Revision: TruncateUTF8Bytes(sanitizeSingleLine(it.Ref.Revision), maxSourceCursorBytes),
		At:       at,
	})
	if len(data.DismissedTriageRefs) > maxDismissedTriageRefs {
		data.DismissedTriageRefs = append([]DismissedTriageRef(nil), data.DismissedTriageRefs[len(data.DismissedTriageRefs)-maxDismissedTriageRefs:]...)
	}
}

func (data *storeData) removeDismissedTriageRef(project protocol.ProjectID, key string) {
	for i := range data.DismissedTriageRefs {
		if data.DismissedTriageRefs[i].Project == project && data.DismissedTriageRefs[i].RefKey == key {
			data.DismissedTriageRefs = slices.Delete(data.DismissedTriageRefs, i, i+1)
			return
		}
	}
}

func (data *storeData) pruneProjectTriage(project protocol.ProjectID) {
	total := 0
	type pruneEntry struct {
		idx       int
		updatedAt int64
		id        uint64
		dismissed bool
	}
	var nonOpen, openEntries []pruneEntry
	for i, it := range data.TriageItems {
		if it.Project != project {
			continue
		}
		total++
		entry := pruneEntry{idx: i, updatedAt: it.UpdatedAt, id: it.ID, dismissed: it.Status == TriageDismissed}
		if it.Status != TriageOpen {
			nonOpen = append(nonOpen, entry)
		} else {
			openEntries = append(openEntries, entry)
		}
	}
	excess := total - MaxProjectTriageItems
	if excess <= 0 {
		return
	}
	sortOldestFirst := func(entries []pruneEntry) {
		slices.SortStableFunc(entries, func(a, b pruneEntry) int {
			if a.updatedAt != b.updatedAt {
				if a.updatedAt < b.updatedAt {
					return -1
				}
				return 1
			}
			if a.id < b.id {
				return -1
			}
			if a.id > b.id {
				return 1
			}
			return 0
		})
	}
	sortOldestFirst(nonOpen)
	drop := make(map[int]bool, excess)
	dropped := 0
	for i := 0; i < len(nonOpen) && dropped < excess; i++ {
		if nonOpen[i].dismissed {
			it := data.TriageItems[nonOpen[i].idx]
			data.recordDismissedTriageRef(project, it, it.UpdatedAt)
		}
		drop[nonOpen[i].idx] = true
		dropped++
	}
	if dropped < excess {
		sortOldestFirst(openEntries)
		for i := 0; i < len(openEntries) && dropped < excess; i++ {
			drop[openEntries[i].idx] = true
			dropped++
		}
	}
	if dropped == 0 {
		return
	}
	kept := data.TriageItems[:0]
	for i, it := range data.TriageItems {
		if !drop[i] {
			kept = append(kept, it)
		}
	}
	data.TriageItems = kept
}

func triageContentChanged(existing, incoming TriageItem) bool {
	return existing.Ref.Revision != incoming.Ref.Revision ||
		existing.Ref.URL != incoming.Ref.URL ||
		existing.Ref.Key != incoming.Ref.Key ||
		existing.Title != incoming.Title ||
		existing.Summary != incoming.Summary ||
		existing.Author != incoming.Author ||
		existing.CIState != incoming.CIState ||
		!sameNormalizedLabels(existing.Labels, incoming.Labels)
}

// UpsertTriageItems atomically inserts or updates polled triage items for a
// project source. Items matching an existing board card's ExternalRefs are
// linked with CardID and marked promoted (never creating duplicate open triage
// items). Returns only newly created or meaningfully changed open triage items.
func (s *Store) UpsertTriageItems(node protocol.NodeID, project protocol.ProjectID, sourceID string, drafts []TriageItem, nowMs int64) ([]TriageItem, error) {
	if project == (protocol.ProjectID{}) {
		return nil, errors.New("triage project is required")
	}
	if len(drafts) == 0 {
		return nil, nil
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	normalized := make([]TriageItem, 0, len(drafts))
	seenInBatch := make(map[string]int, len(drafts))
	for _, raw := range drafts {
		item, err := normalizeTriageDraft(project, sourceID, raw, nowMs)
		if err != nil {
			continue
		}
		mk := externalRefMatchKey(item.Ref)
		if prevIdx, dup := seenInBatch[mk]; dup {
			normalized[prevIdx] = item
			continue
		}
		seenInBatch[mk] = len(normalized)
		normalized = append(normalized, item)
	}
	if len(normalized) == 0 {
		return nil, nil
	}

	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}

	changed, mutated, err := data.upsertTriage(node, project, normalized, nowMs)
	if err != nil || !mutated {
		return changed, err
	}
	return changed, s.save(data)
}

func resolvedTriageUpdatedAt(existing, incoming TriageItem) int64 {
	if incoming.Ref.UpdatedAt > 0 {
		return incoming.Ref.UpdatedAt
	}
	if incoming.UpdatedAt > 0 {
		return incoming.UpdatedAt
	}
	return existing.UpdatedAt
}

func (data *storeData) upsertTriage(node protocol.NodeID, project protocol.ProjectID, normalized []TriageItem, nowMs int64) ([]TriageItem, bool, error) {
	boardRefs := data.boardCardRefsByProject(node, project)
	triageIdx := make(map[string]int, len(data.TriageItems))
	for i, existing := range data.TriageItems {
		if existing.Project == project {
			triageIdx[externalRefMatchKey(existing.Ref)] = i
		}
	}
	tombstones := make(map[string]DismissedTriageRef)
	for _, tb := range data.DismissedTriageRefs {
		if tb.Project == project {
			tombstones[tb.RefKey] = tb
		}
	}

	var newOrChanged []TriageItem
	mutated := false

	for _, incoming := range normalized {
		mk := externalRefMatchKey(incoming.Ref)
		cardID, linkedOnBoard := boardRefs[mk]
		idx, found := triageIdx[mk]

		if found {
			existing := &data.TriageItems[idx]
			if linkedOnBoard {
				if existing.Status != TriagePromoted || existing.CardID != cardID || triageContentChanged(*existing, incoming) {
					existing.Ref = incoming.Ref
					existing.Key = incoming.Key
					existing.Title = incoming.Title
					existing.Summary = incoming.Summary
					existing.Author = incoming.Author
					existing.Labels = slices.Clone(incoming.Labels)
					existing.CIState = incoming.CIState
					existing.Status = TriagePromoted
					existing.CardID = cardID
					existing.UpdatedAt = resolvedTriageUpdatedAt(*existing, incoming)
					mutated = true
				} else if incoming.Ref.UpdatedAt > 0 && existing.UpdatedAt != incoming.Ref.UpdatedAt {
					existing.UpdatedAt = incoming.Ref.UpdatedAt
					mutated = true
				}
				continue
			}
			switch existing.Status {
			case TriageOpen:
				if triageContentChanged(*existing, incoming) {
					data.NextTriageSeq++
					existing.Ref = incoming.Ref
					existing.Key = incoming.Key
					existing.SourceID = incoming.SourceID
					existing.SubscriptionContact = ""
					existing.Title = incoming.Title
					existing.Summary = incoming.Summary
					existing.Author = incoming.Author
					existing.Labels = slices.Clone(incoming.Labels)
					existing.CIState = incoming.CIState
					existing.UpdatedAt = resolvedTriageUpdatedAt(*existing, incoming)
					existing.UpdatedSeq = data.NextTriageSeq
					mutated = true
					newOrChanged = append(newOrChanged, cloneTriageItem(*existing))
				} else if incoming.Ref.UpdatedAt > 0 && existing.UpdatedAt != incoming.Ref.UpdatedAt {
					existing.UpdatedAt = incoming.Ref.UpdatedAt
					mutated = true
				}
			case TriagePromoted, TriageDismissed:
				if triageContentChanged(*existing, incoming) {
					existing.Ref = incoming.Ref
					existing.Key = incoming.Key
					existing.Title = incoming.Title
					existing.Summary = incoming.Summary
					existing.Author = incoming.Author
					existing.Labels = slices.Clone(incoming.Labels)
					existing.CIState = incoming.CIState
					existing.UpdatedAt = resolvedTriageUpdatedAt(*existing, incoming)
					mutated = true
				} else if incoming.Ref.UpdatedAt > 0 && existing.UpdatedAt != incoming.Ref.UpdatedAt {
					existing.UpdatedAt = incoming.Ref.UpdatedAt
					mutated = true
				}
			}
			continue
		}

		if !linkedOnBoard {
			if tb, dismissed := tombstones[mk]; dismissed {
				if tb.Revision == "" || incoming.Ref.Revision == "" || tb.Revision == incoming.Ref.Revision {
					continue
				}
				delete(tombstones, mk)
				data.removeDismissedTriageRef(project, mk)
			}
		}

		// Brand new triage entry.
		id, err := data.allocTriageID()
		if err != nil {
			return nil, false, err
		}
		incoming.ID = id
		incoming.FirstSeenAt = nowMs
		if linkedOnBoard {
			incoming.Status = TriagePromoted
			incoming.CardID = cardID
		} else {
			data.NextTriageSeq++
			incoming.Status = TriageOpen
			incoming.UpdatedSeq = data.NextTriageSeq
			newOrChanged = append(newOrChanged, cloneTriageItem(incoming))
		}
		triageIdx[mk] = len(data.TriageItems)
		data.TriageItems = append(data.TriageItems, incoming)
		mutated = true
	}

	if mutated {
		data.pruneProjectTriage(project)
	}
	sortTriageItems(newOrChanged)
	return newOrChanged, mutated, nil
}

func defaultTriageTaskDescription(it TriageItem) string {
	var parts []string
	if strings.TrimSpace(it.Summary) != "" {
		parts = append(parts, strings.TrimSpace(it.Summary))
	}
	var meta []string
	if it.Ref.Key != "" {
		meta = append(meta, it.Ref.Provider+"/"+it.Ref.Kind+": "+it.Ref.Key)
	} else {
		meta = append(meta, it.Ref.Provider+"/"+it.Ref.Kind+": "+it.Ref.ID)
	}
	if it.Author != "" {
		meta = append(meta, "author: "+it.Author)
	}
	if it.CIState != "" {
		meta = append(meta, "CI: "+it.CIState)
	}
	if len(meta) > 0 {
		parts = append(parts, strings.Join(meta, " · "))
	}
	if it.Ref.URL != "" {
		parts = append(parts, it.Ref.URL)
	}
	return strings.Join(parts, "\n\n")
}

func (data *storeData) closeTriageInbox(item TriageItem, state string, now int64) {
	for i := range data.Inbox {
		row := &data.Inbox[i]
		if row.TriageID == item.ID && row.Project == item.Project && row.State == InboxOpen {
			row.State = state
			row.ResolvedAt = max(row.CreatedAt, now)
		}
	}
	data.pruneClosedInbox()
}

// PromoteTriageItem converts a triage item into a Todo board card carrying
// ExternalRefs: []ExternalRef{item.Ref} and links CardID on the triage item.
// If the triage item is already promoted (or an existing board card already
// carries the same ExternalRef), it links and returns that card idempotently.
func (s *Store) PromoteTriageItem(
	project protocol.ProjectID,
	triageID uint64,
	node protocol.NodeID,
	owner, createdBy, titleOverride, descOverride string, criteriaOverride []string,
) (TriageItem, Item, error) {
	return s.PromoteTriageItemInGroup(project, triageID, node, owner, "", createdBy, titleOverride, descOverride, criteriaOverride)
}

// PromoteTriageItemInGroup is PromoteTriageItem with an optional originating
// squad key ("team:<id>") recorded on newly created cards so Squad chats can
// start the card and inherit Squad execution permissions.
func (s *Store) PromoteTriageItemInGroup(
	project protocol.ProjectID,
	triageID uint64,
	node protocol.NodeID,
	owner, sourceGroup, createdBy, titleOverride, descOverride string, criteriaOverride []string,
) (TriageItem, Item, error) {
	if project == (protocol.ProjectID{}) || triageID == 0 {
		return TriageItem{}, Item{}, ErrTriageItemNotFound
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return TriageItem{}, Item{}, err
	}
	idx := slices.IndexFunc(data.TriageItems, func(it TriageItem) bool {
		return it.ID == triageID && it.Project == project
	})
	if idx < 0 {
		return TriageItem{}, Item{}, ErrTriageItemNotFound
	}
	triage := &data.TriageItems[idx]

	if triage.Status == TriagePromoted && triage.CardID != 0 {
		if existingCard, err := data.item(triage.CardID); err == nil {
			return cloneTriageItem(*triage), *existingCard, nil
		}
	}

	now := time.Now().UnixMilli()
	card, err := data.triageCard(*triage, project, node, owner, sourceGroup, createdBy, titleOverride, descOverride, criteriaOverride, now)
	if err != nil {
		return TriageItem{}, Item{}, err
	}
	result := data.finishPromotion(triage, card.ID, now)
	if err := s.save(data); err != nil {
		return TriageItem{}, Item{}, err
	}
	return result, card, nil
}

func (data *storeData) finishPromotion(triage *TriageItem, cardID uint64, now int64) TriageItem {
	triage.Status = TriagePromoted
	triage.CardID = cardID
	triage.UpdatedAt = max(triage.UpdatedAt, now)
	result := cloneTriageItem(*triage)
	data.closeTriageInbox(result, InboxResolved, now)
	data.pruneProjectTriage(result.Project)
	return result
}

// PromoteToProjects commits all selected tasks and the source disposition together.
// The source may have changed since the desktop opened its confirmation dialog.
func (s *Store) PromoteToProjects(project protocol.ProjectID, id uint64, node protocol.NodeID, targets []protocol.ProjectID, owner, actor, title string, link uint64) (TriageItem, []Item, error) {
	result, err := s.PromoteFeedback([]FeedbackTarget{{Project: project, ID: id}}, node, targets, Draft{Owner: owner, CreatedBy: actor, Title: title}, link)
	return result.Triage, result.Cards, err
}

// MaxFeedbackBatch limits one inbox mutation.
const MaxFeedbackBatch = 1000

// FeedbackTarget identifies one selected inbox item in its original scope.
type FeedbackTarget struct {
	Project protocol.ProjectID `json:"project,omitzero"`
	ID      uint64             `json:"id"`
}

// PromoteFeedbackBatch validates each binding against the same snapshot and
// saves once. A stale selection or invalid link leaves the entire batch open.
func (s *Store) PromoteFeedbackBatch(batch []FeedbackTarget, node protocol.NodeID, targets []protocol.ProjectID, owner, actor string, link uint64) error {
	_, err := s.PromoteFeedback(batch, node, targets, Draft{Owner: owner, CreatedBy: actor}, link)
	return err
}

// FeedbackPromotion includes card details for a single selection and only the
// start decisions created by this commit, never older pending decisions.
type FeedbackPromotion struct {
	Triage TriageItem
	Cards  []Item
	Starts []InboxItem
}

// PromoteFeedback commits the entire selection before exposing new decisions
// to the caller. The caller, not the source, decides whether to send them.
func (s *Store) PromoteFeedback(batch []FeedbackTarget, node protocol.NodeID, targets []protocol.ProjectID, draft Draft, link uint64) (FeedbackPromotion, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return FeedbackPromotion{}, err
	}
	var result FeedbackPromotion
	for _, ref := range batch {
		triage, cards, err := data.promoteToProjects(ref.Project, ref.ID, node, targets, draft, link, nil, &result.Starts)
		if err != nil {
			return FeedbackPromotion{}, err
		}
		if len(batch) == 1 {
			result.Triage, result.Cards = triage, cards
		}
	}
	if err := s.save(data); err != nil {
		return FeedbackPromotion{}, err
	}
	return result, nil
}

// RouteFeedback promotes a poll batch with one load and one commit. A replay,
// stale binding or concurrent manual decision must never cause a second start.
func (s *Store) RouteFeedback(src ProjectSource, node protocol.NodeID, ids ...uint64) ([]uint64, error) {
	targets := src.ExecutionProjects()
	if len(ids) == 0 || !src.TaskSource() || !src.Enabled || (src.Mode != SourceSmart && src.Mode != SourceAuto) || len(targets) != 1 {
		return nil, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var created []uint64
	for _, id := range ids {
		_, cards, err := data.promoteToProjects(src.Project, id, node, targets, Draft{Owner: src.SubscriptionContact, CreatedBy: "system:inbox"}, 0, &src, nil)
		if errors.Is(err, ErrRevisionConflict) || errors.Is(err, ErrTriageItemNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		created = append(created, cards[0].ID)
	}
	if len(created) > 0 {
		if err := s.save(data); err != nil {
			return nil, err
		}
	}
	return created, nil
}

func (data *storeData) promoteToProjects(project protocol.ProjectID, id uint64, node protocol.NodeID, targets []protocol.ProjectID, draft Draft, link uint64, expected *ProjectSource, starts *[]InboxItem) (TriageItem, []Item, error) {
	owner := draft.Owner
	if !validProjectSet(targets) || link != 0 && len(targets) != 1 {
		return TriageItem{}, nil, errors.New("invalid target projects")
	}
	idx := slices.IndexFunc(data.TriageItems, func(t TriageItem) bool { return t.ID == id && t.Project == project })
	if idx < 0 {
		return TriageItem{}, nil, ErrTriageItemNotFound
	}
	t := &data.TriageItems[idx]
	if t.Status != TriageOpen {
		return TriageItem{}, nil, ErrRevisionConflict
	}
	allowed := []protocol.ProjectID{project}
	if i := data.sourceIndex(project, t.SourceID); i >= 0 {
		src := data.Sources[i]
		if expected != nil && (src.ID != expected.ID || src.Revision != expected.Revision || !src.Enabled || src.Mode != expected.Mode || src.SubscriptionContact != owner || src.Binding != expected.Binding || src.CreatedAt != expected.CreatedAt) {
			return TriageItem{}, nil, ErrRevisionConflict
		}
		allowed = src.ExecutionProjects()
	} else if expected != nil {
		return TriageItem{}, nil, ErrRevisionConflict
	}
	for _, pid := range targets {
		if len(allowed) > 0 && !slices.Contains(allowed, pid) {
			return TriageItem{}, nil, errors.New("project outside source scope")
		}
	}
	now := time.Now().UnixMilli()
	cards := make([]Item, 0, len(targets))
	for _, pid := range targets {
		if link != 0 {
			card, err := data.item(link)
			if err != nil || card.Node != node || card.Project != pid || card.Status == Cancelled {
				return TriageItem{}, nil, ErrRevisionConflict
			}
			if other, ok := data.findBoardCardByRef(node, pid, t.Ref); ok && other != card.ID {
				return TriageItem{}, nil, ErrRevisionConflict
			}
			refs, err := card.ExternalRefs.Upsert(t.Ref)
			if err != nil {
				return TriageItem{}, nil, err
			}
			card.ExternalRefs = refs
			card.Revision++
			card.UpdatedAt = max(card.UpdatedAt, now)
			data.appendRecord(*card, TaskRecord{Kind: RecordEdited, Owner: card.Owner, Status: card.Status})
			cards = append(cards, *card)
			continue
		}
		_, existed := data.findBoardCardByRef(node, pid, t.Ref)
		if expected != nil && (existed || !currentContactLead(owner)) {
			return TriageItem{}, nil, ErrRevisionConflict
		}
		card, err := data.triageCard(*t, pid, node, owner, "", draft.CreatedBy, draft.Title, draft.Description, draft.AcceptanceCriteria, now)
		if err != nil {
			return TriageItem{}, nil, err
		}
		if !existed && currentContactLead(owner) {
			notice := InboxItem{Key: SourceStartKey(card.ID), Kind: InboxDecision, Project: pid, Item: card.ID, Recipient: owner, SourceID: t.SourceID, Title: TruncateUTF8Bytes(card.Title, maxInboxTitleBytes), Body: TruncateUTF8Bytes(t.Summary, maxInboxBodyBytes)}
			entry, created, _, err := data.upsertInboxItem(notice, now, false)
			if err != nil {
				return TriageItem{}, nil, err
			}
			if created && starts != nil {
				*starts = append(*starts, entry)
			}
		}
		cards = append(cards, card)
	}
	if len(cards) > 1 {
		t.CardIDs = make([]uint64, len(cards))
		for i, card := range cards {
			t.CardIDs[i] = card.ID
		}
	}
	return data.finishPromotion(t, cards[0].ID, now), cards, nil
}

func (data *storeData) triageCard(triage TriageItem, project protocol.ProjectID, node protocol.NodeID, owner, sourceGroup, createdBy, titleOverride, descOverride string, criteriaOverride []string, now int64) (Item, error) {
	if existingID, found := data.findBoardCardByRef(node, project, triage.Ref); found {
		if existingCard, err := data.item(existingID); err == nil {
			return *existingCard, nil
		}
	}
	title := strings.TrimSpace(titleOverride)
	if title == "" {
		title = triage.Title
	}
	desc := strings.TrimSpace(descOverride)
	if desc == "" {
		desc = defaultTriageTaskDescription(triage)
	}
	draft, err := normalizeTaskDraft(Draft{
		Title:              title,
		Node:               node,
		Project:            project,
		Description:        desc,
		AcceptanceCriteria: criteriaOverride,
		Owner:              owner,
		CreatedBy:          createdBy,
		ExternalRefs:       []protocol.ExternalRef{triage.Ref},
	})
	if err != nil {
		return Item{}, err
	}
	if err := checkWorkOwner(Item{}, Todo, draft.Owner); err != nil {
		return Item{}, err
	}
	refs, err := NewExternalRefs(draft.ExternalRefs)
	if err != nil {
		return Item{}, err
	}
	cleanGroup := strings.TrimSpace(sourceGroup)
	if !strings.HasPrefix(cleanGroup, "team:") {
		cleanGroup = ""
	}
	card := Item{
		ID:                 data.nextItemID(),
		Revision:           1,
		Title:              draft.Title,
		Status:             Todo,
		Node:               draft.Node,
		Project:            draft.Project,
		Description:        draft.Description,
		AcceptanceCriteria: criteriaOf(draft.AcceptanceCriteria),
		Owner:              draft.Owner,
		SourceGroup:        cleanGroup,
		CreatedBy:          draft.CreatedBy,
		CreatedAt:          now,
		UpdatedAt:          now,
		ExternalRefs:       refs,
	}
	if err := data.indexNodeWork(card); err != nil {
		return Item{}, err
	}
	data.Items = append(data.Items, card)
	data.appendRecord(card, TaskRecord{Kind: RecordCreated, Owner: card.Owner, Status: Todo})

	return card, nil
}

// DismissTriageItem marks an open triage item as dismissed so future unchanged
// polls ignore it.
func (s *Store) DismissTriageItem(project protocol.ProjectID, triageID uint64) (TriageItem, error) {
	if triageID == 0 {
		return TriageItem{}, ErrTriageItemNotFound
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return TriageItem{}, err
	}
	idx := slices.IndexFunc(data.TriageItems, func(it TriageItem) bool {
		return it.ID == triageID && it.Project == project
	})
	if idx < 0 {
		return TriageItem{}, ErrTriageItemNotFound
	}
	triage := &data.TriageItems[idx]
	if triage.Status == TriagePromoted {
		return TriageItem{}, fmt.Errorf("%w: promoted triage item is already linked to task #%d", ErrRevisionConflict, triage.CardID)
	}
	if triage.Status == TriageDismissed {
		return cloneTriageItem(*triage), nil
	}
	triage.Status = TriageDismissed
	triage.UpdatedAt = max(triage.UpdatedAt, time.Now().UnixMilli())
	data.recordDismissedTriageRef(project, *triage, triage.UpdatedAt)
	result := cloneTriageItem(*triage)
	data.closeTriageInbox(result, InboxDismissed, triage.UpdatedAt)
	data.pruneProjectTriage(project)
	if err := s.save(data); err != nil {
		return TriageItem{}, err
	}
	return result, nil
}

// DismissOpenTriageItems dismisses the listed items of project that are
// still open in one write, skipping promoted, dismissed and unknown IDs.
func (s *Store) DismissOpenTriageItems(project protocol.ProjectID, ids []uint64) ([]TriageItem, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var dismissed []TriageItem
	for i := range data.TriageItems {
		triage := &data.TriageItems[i]
		if triage.Project != project || triage.Status != TriageOpen || !slices.Contains(ids, triage.ID) {
			continue
		}
		triage.Status = TriageDismissed
		triage.UpdatedAt = max(triage.UpdatedAt, now)
		data.recordDismissedTriageRef(project, *triage, triage.UpdatedAt)
		dismissed = append(dismissed, cloneTriageItem(*triage))
	}
	if len(dismissed) == 0 {
		return nil, nil
	}
	for _, item := range dismissed {
		data.closeTriageInbox(item, InboxDismissed, item.UpdatedAt)
	}
	data.pruneProjectTriage(project)
	if err := s.save(data); err != nil {
		return nil, err
	}
	return dismissed, nil
}
