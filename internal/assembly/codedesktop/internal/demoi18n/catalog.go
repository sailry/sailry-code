// Package demoi18n loads structured demo content without trimming Markdown or punctuation.
package demoi18n

import (
	"embed"
	"encoding/json"
	"strings"
)

//go:embed locales/*.json
var files embed.FS

func Load(locale string) (Catalog, error) {
	lang := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		lang = "zh-CN"
	}
	data, err := files.ReadFile("locales/" + lang + ".json")
	if err != nil {
		return Catalog{}, err
	}
	var catalog Catalog
	err = json.Unmarshal(data, &catalog)
	return catalog, err
}

type Catalog struct {
	Plans PlanCopy

	BeaconName             string
	HarborName             string
	BeaconReadme           string
	BeaconOnboardingBefore string
	BeaconOnboardingAfter  string
	BeaconChecklist        string
	HarborReadme           string

	MayaName                string
	MayaDesc                string
	MayaInstructions        string
	LiamName                string
	LiamDesc                string
	LiamInstructions        string
	NoahName                string
	NoahDesc                string
	NoahInstructions        string
	DefaultTeamName         string
	DefaultTeamDesc         string
	DefaultTeamInstructions string
	DesignTeamName          string
	DesignTeamDesc          string
	DesignTeamInstructions  string

	BotSourceTitle          string
	BotSourceUser           string
	BotSourceAssistant      string
	BotSourceTurn2User      string
	BotSourceTurn2Assistant string

	MayaDeskTitle        string
	MayaDeskTaskShort    string
	MayaDeskUserFmt      string
	MayaDeskAssistantFmt string

	LiamDeskTitle        string
	LiamDeskTaskShort    string
	LiamDeskUserFmt      string
	LiamDeskAssistantFmt string

	SquadDeskTitle             string
	SquadDeskTurn1User         string
	SquadDeskTurn1AssistantFmt string
	SquadDeskTurn2User         string
	SquadDeskTurn2AssistantFmt string

	T1Title    string
	T1Desc     string
	T1Criteria []string

	T2Title         string
	T2Desc          string
	T2Criteria      []string
	T2Question      string
	T2ExecUser      string
	T2ExecAssistant string

	T3Title    string
	T3Desc     string
	T3Criteria []string

	T4Title    string
	T4Desc     string
	T4Criteria []string

	T5Title                    string
	T5Desc                     string
	T5Criteria                 []string
	T5Delivery                 string
	T5PreReviewNote            string
	T5OwnerAsk                 string
	ReleaseChannel             string
	HarborIssue, HarborSummary string
	BeaconIssue, BeaconSummary string
	HarborLinkedSummary        string
	DuplicateTitle             string
	DuplicateSummary           string
	T5ExecTurn1User            string
	T5ExecTurn1Assistant       string
	T5ExecTurn2User            string
	T5ExecTurn2Assistant       string

	T6Title      string
	T6Desc       string
	T6Criteria   []string
	T6Delivery   string
	T6ReviewNote string

	ChatTitle          string
	ChatTurn1User      string
	ChatTurn1Assistant string

	DatabaseName string
	SshName      string
	DbCheckRows  [][4]string

	NoticeInputTitle  string
	NoticeReviewTitle string

	// Project reports and owner-facing Records entries.
	BeaconGoal, HarborGoal      string
	BeaconBrief                 Report
	HarborUpdate                Report
	DecisionTitle, DecisionBody string
	DecisionOptions             []string
	BlockedTitle, BlockedBody   string
	ApprovalTitle, ApprovalBody string
	InboxSamples                []InboxSample
}

type InboxSample struct {
	Repo, Ref, Title, Summary, Author string
	Labels                            []string
	Processed                         bool
}

type Report struct {
	Summary                  string
	Done, Doing, Risks, Next []string
}

type PlanCopy struct {
	Timezone, DailyName, DailyInstructions, IncidentName, IncidentInstructions string
	WeeklyName, WeeklyInstructions, ReleaseName, ReleaseInstructions, Summary  string
}
