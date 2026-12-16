package tasks

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type ExternalMemberRole string

const (
	ExternalMemberOwner    ExternalMemberRole = "owner"
	ExternalMemberMember   ExternalMemberRole = "member"
	ExternalMemberObserver ExternalMemberRole = "observer"
)

type ExternalMember struct {
	ExternalID string             `json:"external_id"`
	Name       string             `json:"name,omitempty"`
	AvatarURL  string             `json:"avatar_url,omitempty"`
	Role       ExternalMemberRole `json:"role"`
}

// WebSocketConnectionKey identifies the shared plugin connection for this target.
func (s ProjectSource) WebSocketConnectionKey() string {
	for _, key := range []string{"app_id", "corp_id", "connection_key"} {
		if id := strings.TrimSpace(s.Config[key]); id != "" {
			return id
		}
	}
	if s.Target != "" {
		return s.Target
	}
	return s.ID
}

func (s ProjectSource) ExternalMemberByID(id string) (ExternalMember, bool) {
	for _, m := range s.ExternalMembers {
		if m.ExternalID == id {
			return m, true
		}
	}
	if id != "" && id == s.OwnerExternalID {
		return ExternalMember{ExternalID: id, Role: ExternalMemberOwner}, true
	}
	return ExternalMember{}, false
}

func ValidSenderAvatar(raw string) bool {
	if raw == "" {
		return true
	}
	return (protocol.ConversationExternalSender{ExternalID: "avatar", AvatarURL: raw}).Validate() == nil
}

func validateExternalMembers(s ProjectSource) error {
	if len(s.ExternalMembers) > 128 {
		return errors.New("channel supports up to 128 external members")
	}
	seen := map[string]bool{}
	for _, m := range s.ExternalMembers {
		if !validSourceValue(m.ExternalID, 128) || seen[m.ExternalID] || (m.Name != "" && !validSourceValue(m.Name, 128)) || !ValidSenderAvatar(m.AvatarURL) {
			return errors.New("invalid or duplicate external member")
		}
		if m.Role != ExternalMemberMember && m.Role != ExternalMemberObserver && m.Role != ExternalMemberOwner || m.ExternalID == s.OwnerExternalID && m.Role != ExternalMemberOwner {
			return errors.New("invalid or conflicting external member role")
		}
		seen[m.ExternalID] = true
	}
	return nil
}

var issueProjectKey = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,127}$")

// FeedAccountAllowsURL matches the HTTPS authority advertised by a connector,
// including non-default ports. Node checks the same origin before injecting secrets.
func FeedAccountAllowsURL(rawURL string, allowedHosts []string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return false
	}
	host := strings.TrimSuffix(u.Host, ":443")
	return slices.ContainsFunc(allowedHosts, func(allowed string) bool {
		return strings.EqualFold(strings.TrimSuffix(allowed, ":443"), host)
	})
}

func validJiraJQLFragment(jql string) bool {
	if len(jql) > maxSourceQueryBytes || strings.ContainsFunc(jql, unicode.IsControl) {
		return false
	}
	depth := 0
	var quote rune
	escaped := false
	var unquoted strings.Builder
	for _, r := range jql {
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			unquoted.WriteByte(' ')
		case '(':
			depth++
			unquoted.WriteRune(r)
		case ')':
			depth--
			if depth < 0 {
				return false
			}
			unquoted.WriteRune(r)
		default:
			unquoted.WriteRune(r)
		}
	}
	if depth != 0 || quote != 0 {
		return false
	}
	tokens := strings.Fields(strings.ToUpper(unquoted.String()))
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == "ORDER" && tokens[i+1] == "BY" {
			return false
		}
	}
	return true
}

var sheetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var tencentFilePattern = regexp.MustCompile(`^[A-Za-z0-9_$-]+$`)

func normalizeFeedbackFields(s *ProjectSource) error {
	if s.Kind != SourceKindGitLabProject {
		s.GitLabProjectPath = ""
	}
	if s.Kind != SourceKindLinearTeam {
		s.LinearTeamKey = ""
		s.LinearStates = nil
	}
	if s.Kind != SourceKindJiraProject {
		s.JiraProjectKey = ""
		s.JiraJQL = ""
	}
	if !s.Kind.TableSource() {
		s.Table, s.ResultField = "", ""
	}
	if s.Kind != SourceKindRSSFeed {
		s.FeedURL = ""
	}
	if !s.Kind.Channel() {
		s.ExternalMembers = nil
	}
	if s.Kind != SourceKindGitHubRepo {
		s.Branch, s.Labels = "", nil
	}
	if s.Kind != SourceKindSentryProject {
		s.SentryOrg, s.SentryProject, s.SentryQuery = "", "", ""
	}
	switch s.Kind {
	case SourceKindGitHubRepo, SourceKindBitbucketRepo, SourceKindGiteeRepo, SourceKindGiteaRepo:
	case SourceKindGitLabProject:
		s.Owner, s.Repo = "", ""
	default:
		s.Owner, s.Repo = "", ""
		s.IncludeIssues, s.IncludePRs, s.IncludeCI = false, false, false
	}
	switch s.Kind {
	case SourceKindPlugin, SourceKindChannel:
		return validateExternalMembers(*s)
	case SourceKindGiteeRepo, SourceKindGiteaRepo:
		s.IncludeCI = false
	case SourceKindGitLabProject:
		s.GitLabProjectPath = strings.TrimSpace(s.GitLabProjectPath)
		parts := strings.Split(s.GitLabProjectPath, "/")
		if len(parts) < 2 || len(s.GitLabProjectPath) > 240 {
			return errors.New("GitLab group and project path are required")
		}
		for _, p := range parts {
			if !validPathSegmentToken(p, maxSourceTokenBytes) {
				return errors.New("invalid GitLab project path")
			}
		}
	case SourceKindLinearTeam:
		s.LinearTeamKey = strings.TrimSpace(s.LinearTeamKey)
		if !issueProjectKey.MatchString(s.LinearTeamKey) {
			return errors.New("invalid Linear team key")
		}
		var err error
		s.LinearStates, err = normalizeLabels(s.LinearStates, maxSourceLabels, maxSourceLabelBytes, false)
		return err
	case SourceKindJiraProject:
		s.JiraProjectKey = strings.TrimSpace(s.JiraProjectKey)
		s.JiraJQL = strings.TrimSpace(s.JiraJQL)
		if !issueProjectKey.MatchString(s.JiraProjectKey) || !validJiraJQLFragment(s.JiraJQL) {
			return errors.New("invalid Jira project key or filter")
		}
		return nil
	case SourceKindTencentDocs, SourceKindDingTable, SourceKindWeComTable, SourceKindBitable:
		raw := strings.TrimSpace(s.Table)
		if s.Kind == SourceKindBitable && strings.HasPrefix(raw, "https://") {
			u, err := url.Parse(raw)
			if err != nil || u.User != nil || !strings.HasSuffix(u.Hostname(), ".feishu.cn") || !strings.HasPrefix(u.Path, "/base/") {
				return errors.New("invalid Feishu base link")
			}
			raw = strings.TrimPrefix(u.Path, "/base/") + "/" + u.Query().Get("table")
		}
		app, table, ok := strings.Cut(raw, "/")
		if !ok || !validPathSegmentToken(app, 128) || s.Kind == SourceKindBitable && !strings.HasPrefix(table, "tbl") || !validPathSegmentToken(table, 128) {
			return errors.New("specify the document ID and sheet ID separated by a slash")
		}
		if s.Kind != SourceKindBitable {
			docID := sheetIDPattern
			if s.Kind == SourceKindTencentDocs {
				docID = tencentFilePattern
			}
			if !docID.MatchString(app) || !sheetIDPattern.MatchString(table) {
				return errors.New("invalid document or sheet ID")
			}
		}
		s.Table = raw
		s.ResultField = strings.TrimSpace(s.ResultField)
		if s.TwoWay.CloseIssueOnDone || s.TwoWay != (SourceTwoWay{}) && !validSourceValue(s.ResultField, 128) {
			return errors.New("provide a text column for table write-back")
		}
		if s.TwoWay == (SourceTwoWay{}) {
			s.ResultField = ""
		}
		return nil
	case SourceKindRSSFeed:
		u, err := url.Parse(s.FeedURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(s.FeedURL) > 2048 || strings.ContainsFunc(s.FeedURL, unicode.IsSpace) {
			return errors.New("invalid feed URL")
		}
		ip, _ := netip.ParseAddr(u.Hostname())
		if u.Scheme != "https" && !(u.Scheme == "http" && ip.IsPrivate() && s.Account == (protocol.ConnectorAccountID{})) {
			return errors.New("feed requires HTTPS or an explicit local network HTTP address")
		}
		if s.TwoWay != (SourceTwoWay{}) {
			return errors.New("feed subscriptions are read-only")
		}
		return nil
	case SourceKindBitbucketRepo:
	default:
		return nil
	}
	if !s.IncludeIssues && !s.IncludePRs && !s.IncludeCI {
		return errors.New("enable at least one repository feed")
	}
	return nil
}
