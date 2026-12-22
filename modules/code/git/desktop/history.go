package desktop

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

// pickCommit chooses a commit of the history and opens its changes.
func (pr *repository) pickCommit(id string) {
	pr.view.commitID = id
	pr.changed(gitCommitSelection)
	if pr.host.Read != nil {
		pr.openGitCommit(id)
	} else if pr.Actions != nil && pr.Actions.ReadCommit != nil {
		pr.Actions.ReadCommit(id)
	}
}

type gitHistoryCache struct {
	count        int
	fingerprint  uint64
	lanes        []int
	lanesOK      bool
	lanesValid   bool
	branch       string
	wide         bool
	live         bool
	text         float32
	locale       string
	minute       int64
	commits      []graphCommit
	commitsValid bool
}

func hashUint64(h, v uint64) uint64 {
	for range 8 {
		h ^= v & 0xff
		h *= 1099511628211
		v >>= 8
	}
	return h
}

func hashStr(h uint64, s string) uint64 {
	h = hashUint64(h, uint64(len(s)))
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

func commitsFingerprint(commits []native.WorkspaceCommit) uint64 {
	var h uint64 = 14695981039346656037
	h = hashUint64(h, uint64(len(commits)))
	for _, cm := range commits {
		h = hashStr(h, cm.ID)
		h = hashStr(h, cm.Message)
		h = hashStr(h, cm.Author)
		h = hashUint64(h, uint64(cm.Time.UnixNano()))
		if cm.Parents == nil {
			h = hashUint64(h, 0)
		} else {
			h = hashUint64(h, uint64(len(cm.Parents))+1)
			for _, p := range cm.Parents {
				h = hashStr(h, p)
			}
		}
		h = hashUint64(h, uint64(len(cm.Refs)))
		for _, r := range cm.Refs {
			h = hashStr(h, r)
		}
	}
	return h
}

// nextHistoryAge follows AgeLabel's minute, hour and day boundaries. Batch
// nearby changes at the original minute cadence, and skip undated pages.
func nextHistoryAge(commits []native.WorkspaceCommit, now time.Time) time.Duration {
	var next time.Duration
	for _, cm := range commits {
		if cm.Time.IsZero() {
			continue
		}
		age := now.Sub(cm.Time)
		var delay time.Duration
		switch {
		case age < time.Minute:
			delay = cm.Time.Add(time.Minute).Sub(now)
		case age < time.Hour:
			return time.Minute
		case age < 24*time.Hour:
			delay = time.Hour - age%time.Hour
		default:
			delay = 24*time.Hour - age%(24*time.Hour)
		}
		if next == 0 || delay < next {
			next = max(time.Minute, delay)
		}
	}
	return next
}

// historyGraph draws the history as a graph and reports whether it could.
func (pr *repository) historyGraph(c *ui.Context, width float32, fp uint64) bool {
	v := &pr.view
	repo := &pr.Data.Repo
	count := len(repo.Commits)
	if count == 0 {
		v.historyCache = gitHistoryCache{}
		return false
	}
	hc := &v.historyCache
	if !hc.lanesValid || hc.count != count || hc.fingerprint != fp {
		hc.lanes, hc.lanesOK = graphLanes(repo.Commits)
		hc.count, hc.fingerprint = count, fp
		hc.lanesValid = true
		hc.commitsValid = false
	}
	if !hc.lanesOK {
		return false
	}
	lanes := hc.lanes
	live := pr.live()
	now := pr.now(c)
	// What a row has for its text: the list's width less the scroll's
	// padding, the graph's own, the lanes, and the short ID with its gap.
	// A narrow row is the subject's: at most one name, the branch checked
	// out first, in up to half of the line, with the count of the others.
	// With more room the names that fit show, and a wide row has the
	// author and the commit's age after the subject. The tooltip says all
	// of it at any width.
	gutter := kit.CommitGraphPad(c) + kit.CommitGraphLanes(c, slices.Max(lanes)+1)
	text := width - 2*graphInset - gutter - kit.CommitGraphPad(c) - 56
	wide := text >= graphWide
	most := 1
	if text >= graphNames {
		most = math.MaxInt
	}
	minute := now.Unix() / 60
	var commits []graphCommit
	if hc.commitsValid && hc.live == live && hc.branch == repo.Branch && hc.wide == wide && hc.text == text && hc.minute == minute && hc.locale == c.Locale() && len(hc.commits) == count {
		commits = hc.commits
	} else {
		commits = make([]graphCommit, count)
		for i, cm := range repo.Commits {
			subject, _, _ := strings.Cut(cm.Message, "\n")
			k := graphCommit{Hash: cm.ID, Message: strings.TrimSpace(subject), Lane: lanes[i], Parents: cm.Parents}
			labels := refLabels(cm.Refs, repo.Branch)
			if wide {
				k.Author = cm.Author
				if !cm.Time.IsZero() {
					k.Author = strings.TrimPrefix(cm.Author+" · "+native.AgeLabel(c, cm.Time, now), " · ")
				}
				k.Refs = fitRefs(labels, (text-6*float32(utf8.RuneCountInString(k.Author)))/2, most)
			} else {
				k.Refs = fitRefs(labels, text/2, most)
			}
			commits[i] = k
		}
		hc.locale = c.Locale()
		hc.live, hc.branch, hc.wide, hc.text, hc.minute, hc.commits, hc.commitsValid = live, repo.Branch, wide, text, minute, commits, true
	}
	return pr.drawGraph(c, commits, gutter, now)
}

// graphNames is the least room for a row's text at which every name that
// fits shows, and graphWide the least at which the author and the age show
// after the subject; narrower, the row's tooltip says them. graphInset is
// the history's padding at each side.
const (
	graphNames = 200
	graphWide  = 340
	graphInset = 4
)

// now is the clock a commit's age is told against: the frame's, or the
// fixture's own in the preview.
func (pr *repository) now(c *ui.Context) time.Time {
	if pr.live() {
		return c.Now()
	}
	return native.PreviewTime
}

// commitTip is a commit's row in full, for the tooltip: a narrow list cuts
// the subject short and leaves the author, the age and names out.
func (pr *repository) commitTip(c *ui.Context, cm native.WorkspaceCommit, now time.Time) string {
	subject, _, _ := strings.Cut(cm.Message, "\n")
	parts := []string{cm.ID[:min(8, len(cm.ID))]}
	if cm.Author != "" {
		parts = append(parts, cm.Author)
	}
	if !cm.Time.IsZero() {
		parts = append(parts, native.AgeLabel(c, cm.Time, now))
	}
	if refs := refLabels(cm.Refs, pr.Data.Repo.Branch); len(refs) > 0 {
		parts = append(parts, strings.Join(refs, ", "))
	}
	return strings.TrimSpace(subject) + "\n" + strings.Join(parts, " · ")
}

// graphLanes gives each commit of a history, newest first, its lane. A lane
// is kept for the commit it awaits: a commit takes the lane awaiting it,
// else the first free one; its first parent then continues its lane,
// unless another child already awaits that parent, where the line joins
// that lane; a merge's other parents each take a free lane. The graph
// draws the line to a parent not listed yet straight down the commit's own
// lane to the end, so that lane is kept for it and nothing is put in its
// way. Nothing but the awaited commit is ever put in a lane, so each line
// the graph draws down a lane ends at the next dot in it. It reports false
// when a commit's parents are not known.
func graphLanes(commits []native.WorkspaceCommit) ([]int, bool) {
	listed := make(map[string]bool, len(commits))
	for _, cm := range commits {
		if cm.Parents == nil {
			return nil, false
		}
		listed[cm.ID] = true
	}
	lanes := make([]int, len(commits))
	var awaited []string // by lane, "" while free
	take := func(id string) int {
		for l, a := range awaited {
			if a == "" {
				awaited[l] = id
				return l
			}
		}
		awaited = append(awaited, id)
		return len(awaited) - 1
	}
	for i, cm := range commits {
		lane := slices.Index(awaited, cm.ID)
		if lane < 0 {
			lane = take(cm.ID)
		}
		lanes[i] = lane
		awaited[lane] = ""
		for n, parent := range cm.Parents {
			switch {
			case !listed[parent]:
				if awaited[lane] == "" {
					awaited[lane] = parent
				}
			case slices.Contains(awaited, parent):
			case n == 0:
				awaited[lane] = parent
			default:
				take(parent)
			}
		}
	}
	return lanes, true
}

// refLabels are the names at a commit as the history shows them: the
// branch checked out first, or HEAD when it is detached there, then the
// tags, the other branches and the remote ones, each once.
func refLabels(refs []string, current string) []string {
	var head, tags, heads, remotes, rest []string
	detached := false
	for _, r := range refs {
		kind, name, _ := strings.Cut(r, "/")
		switch {
		case r == "HEAD":
			detached = true
		case name == "":
			rest = append(rest, r)
		case kind == "heads" && name == current:
			head = []string{name}
		case kind == "heads":
			heads = append(heads, name)
		case kind == "tags":
			tags = append(tags, name)
		case kind == "remotes":
			remotes = append(remotes, name)
		default:
			rest = append(rest, name)
		}
	}
	if detached && head == nil {
		head = []string{"HEAD"}
	}
	var out []string
	for _, name := range slices.Concat(head, tags, heads, remotes, rest) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// fitRefs are the names a row has room for, room DIPs wide and at most
// most of them: the graph draws every name it is given whole, on one line
// with the subject. The first name is cut short when it does not fit, and
// the names left out are counted after the ones shown while there is room
// for the count.
func fitRefs(labels []string, room float32, most int) []string {
	const more = 34 // the width of "+N"
	var out []string
	for i, label := range labels {
		if i >= most {
			break
		}
		if w := chipWidth(label); w <= room {
			out, room = append(out, label), room-w
			continue
		}
		if cut := cutTo(label, room); i == 0 && cut != "" {
			out, room = append(out, cut), room-chipWidth(cut)
		}
		break
	}
	if left := len(labels) - len(out); left > 0 && len(out) > 0 && room >= more {
		out = append(out, "+"+strconv.Itoa(left))
	}
	return out
}

// chipWidth estimates the width of a name's chip with the gap after it: the
// graph's small bold text, wide for CJK.
func chipWidth(label string) float32 {
	w := float32(24)
	for _, r := range label {
		if r >= 0x2E80 {
			w += 10
		} else {
			w += 6
		}
	}
	return w
}

// cutTo is label cut to fit room with an ellipsis, "" when under six
// characters of it would show.
func cutTo(label string, room float32) string {
	runes := []rune(label)
	for n := len(runes) - 1; n >= 6; n-- {
		if cut := string(runes[:n]) + "…"; chipWidth(cut) <= room {
			return cut
		}
	}
	return ""
}
