package resources

import (
	"fmt"
	"strconv"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) branchName() string {
	if name := wire.String(v.status, "branch"); name != "" {
		return name
	}
	if head := short(wire.String(v.status, "head")); head != "" {
		return head
	}
	return "HEAD"
}

func gitNumber(data object, key string) int {
	n, _ := strconv.Atoi(fmt.Sprint(data[key]))
	return max(0, n)
}

func gitChangeLabel(item object, scope string) string {
	if item["conflicted"] == true {
		return i18n.T("git_conflict")
	}
	if dir := parentFolder(wire.String(item, "path")); dir != "" {
		return dir
	}
	if item["untracked"] == true {
		return i18n.T("git_new")
	}
	switch item[scope] {
	case "deleted":
		return i18n.T("git_deleted")
	case "added":
		return i18n.T("git_added")
	case "renamed":
		return i18n.T("git_renamed")
	case "type_changed":
		return i18n.T("git_type_changed")
	}
	return i18n.T("git_modified")
}

// An aggregate diff cannot be apportioned to two sides of a partially
// staged file. Use it only on hosts that report a single changed side.
func gitChangeStats(item object, scope string) (int, int) {
	stats, _ := item[scope+"_diff"].(object)
	if stats == nil && (item["staged"] == nil || item["unstaged"] == nil && item["untracked"] != true && item["conflicted"] != true) {
		stats, _ = item["diff"].(object)
	}
	if stats == nil || stats["truncated"] == true {
		return 0, 0
	}
	return gitNumber(stats, "additions"), gitNumber(stats, "deletions")
}

func gitTime(item object, full bool) string {
	sec := gitNumber(item, "timestamp")
	if sec == 0 {
		return ""
	}
	when, now := time.Unix(int64(sec), 0), time.Now()
	if when.Year() != now.Year() {
		return when.Format("2006-01-02")
	}
	if when.YearDay() == now.YearDay() {
		if full {
			return i18n.With("common_today_at", "time", when.Format("15:04"))
		}
		return when.Format("15:04")
	}
	if full {
		return when.Format("01-02 15:04")
	}
	if now.YearDay() == when.YearDay()+1 {
		return i18n.T("common_yesterday")
	}
	return when.Format("01-02")
}

func (v *View) openCommit(item object) {
	if v.busy || v.detailOpen() {
		return
	}
	id := wire.String(item, "id")
	show := func(data object) {
		meta, _ := data["entry"].(object)
		if id == "" || meta["id"] != id {
			v.issue = i18n.T("git_unexpected_commit")
			return
		}
		files := wire.Objects(data, "files")
		data["files"] = files
		v.commit, v.commitList = data, listState{}
		if len(files) > 0 {
			v.preparePatch(files[0])
		}
	}
	if v.client == nil && v.sample == nil {
		show(object{"entry": item, "files": []object{sampleDiff()}})
		return
	}
	v.gitCall("read_git_commit", false, object{"commit": id}, show)
}
