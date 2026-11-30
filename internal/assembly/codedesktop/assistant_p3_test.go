package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jonboulle/clockwork"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type desktopP3Transport struct {
	routes map[string]*httptest.Server
}

func (r *desktopP3Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" {
		return nil, fmt.Errorf("non-HTTPS request: %v", req.URL)
	}
	target, ok := r.routes[req.URL.Host]
	if !ok {
		return nil, fmt.Errorf("unexpected host %q", req.URL.Host)
	}
	cloned := req.Clone(req.Context())
	serverURL, err := url.Parse(target.URL)
	if err != nil {
		return nil, err
	}
	cloned.URL.Scheme = serverURL.Scheme
	cloned.URL.Host = serverURL.Host
	cloned.Host = req.URL.Host
	return target.Client().Transport.RoundTrip(cloned)
}

func TestAssistantP3SourcesTriageAndExternalRefChips(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))

	const ghToken = "ghp_desktop_p3_token_12345"
	var (
		mu             sync.Mutex
		failPoll401    bool
		ghComments     []string
		ghClosedIssues []string
	)
	githubTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+ghToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		rejectPoll := failPoll401
		mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/sailry/harbor/issues":
			if rejectPoll {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `W/"desktop-v1"`)
			_, _ = w.Write([]byte(`[
				{"number":123,"title":"Fix webhook signature check","body":"Reject empty HMAC header","html_url":"https://github.com/sailry/harbor/issues/123","updated_at":"2026-11-28T09:50:00Z","user":{"login":"alice"},"labels":[{"name":"security"}]},
				{"number":45,"title":"Bump Go toolchain","body":"Update go.mod","html_url":"https://github.com/sailry/harbor/pull/45","updated_at":"2026-11-28T09:55:00Z","user":{"login":"bob"},"pull_request":{"url":"https://api.github.com/repos/sailry/harbor/pulls/45"}}
			]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/sailry/harbor/issues/123/comments":
			mu.Lock()
			ghComments = append(ghComments, string(body))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/sailry/harbor/issues/123":
			mu.Lock()
			ghClosedIssues = append(ghClosedIssues, string(body))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"closed"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer githubTLS.Close()

	owner := nodetest.Start(t, profile, nodetest.NewScript(), node.Options{
		Assembly:      codehost.Assembly(),
		DispatchClock: clock,
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	access := sdktest.Inspect(owner)
	restore := access.SetConnectorHTTPTransport(&desktopP3Transport{
		routes: map[string]*httptest.Server{"api.github.com": githubTLS},
	})
	defer restore()

	cfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	if err := access.Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		body, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(), "INSERT INTO defaults(singleton,revision,config) VALUES(1,1,?1) ON CONFLICT(singleton) DO UPDATE SET config=excluded.config", body)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := access.ConnectBuiltInSecretAccount(t.Context(), nativeprotocol.ConnectorKindGitHub, ghToken, "", "octocat"); err != nil {
		t.Fatalf("ConnectBuiltInSecretAccount failed: %v", err)
	}

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	proj := w.CreateProject("Harbor", t.TempDir())
	callDesktopBoard[workitems.Charter](t, w, "charter_save", proj.ID, map[string]any{
		"project": proj.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Ship Harbor cleanly", "autonomy": workitems.AutonomyPropose,
	})

	// Open Harbor settings from its responsible group.
	openAssistantProjectSettings(w, proj.Name)
	settingsLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	sourcesDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, settingsLabel)
		return d.Bounds
	}
	w.Await("project settings did not open", func() bool { return sourcesDialog().W > 0 })

	// 2. External sources -> Add source -> fill Owner/Repo + enable Close on Done -> Save source.
	clickAssistantNamed(w, sourcesDialog, assistantTaskCatalog.In("en", "assistant_charter_tab_sources"))

	addLabel := assistantTaskCatalog.In("en", "assistant_source_add")
	w.Click(scrollToAssistantControl(w, sourcesDialog, ui.RoleButton, addLabel))
	// The source opens in its own dialog over the project settings.
	sourceForm := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, addLabel)
		return d.Bounds
	}
	w.Await("the source form did not open", func() bool { return sourceForm().W > 0 })
	ownerInput := scrollToAssistantControl(w, sourceForm, ui.RoleTextField, assistantTaskCatalog.In("en", "assistant_source_owner"))
	w.Click(ownerInput)
	w.Tester.Type("sailry")
	repoInput := scrollToAssistantControl(w, sourceForm, ui.RoleTextField, assistantTaskCatalog.In("en", "assistant_source_repo"))
	w.Click(repoInput)
	w.Tester.Type("harbor")

	// The write-back switches are at the form's end: scroll the form to each.
	turnOn := func(label string) {
		t.Helper()
		var sw ui.AccessInfo
		lastY := float32(-1)
		w.Await("the "+label+" switch did not scroll into view", func() bool {
			var ok bool
			d := sourceForm()
			// Scroll it clear of the dialog's action row, or as far as the form goes.
			if sw, ok = assistantColumnControl(w, d, ui.RoleSwitch, label); ok && (sw.Bounds.Y+sw.Bounds.H < d.Y+d.H-96 || sw.Bounds.Y == lastY) {
				return true
			}
			lastY = sw.Bounds.Y
			w.Tester.Scroll(d.X+d.W*2/3, d.Y+d.H/2, 0, 120)
			w.Tester.Frame()
			return false
		})
		w.Click(sw)
		w.Await("the "+label+" switch did not turn on", func() bool {
			sw, ok := assistantColumnControl(w, sourceForm(), ui.RoleSwitch, label)
			return ok && sw.Checked
		})
	}
	turnOn(assistantTaskCatalog.In("en", "assistant_source_comment_on_done"))
	turnOn(assistantTaskCatalog.In("en", "assistant_source_close_on_done"))
	clickAssistantTaskFormButton(w, sourceForm, assistantTaskCatalog.In("en", "assistant_task_save"))

	store := workitems.NewStore(profile)
	w.Await("source did not save and show in sources list", func() bool {
		srcs, err := store.ListProjectSources(proj.ID)
		return err == nil && len(srcs) == 1 && srcs[0].Owner == "sailry" && srcs[0].Repo == "harbor" &&
			srcs[0].TwoWay.CommentOnDone && srcs[0].TwoWay.CloseIssueOnDone &&
			assistantColumnText(w, sourcesDialog(), "sailry/harbor")
	})

	// 3. Click Sync now inside Sources dialog -> polls #123 & PR #45 -> close dialog -> verify both records are stored.
	w.Click(scrollToAssistantControl(w, sourcesDialog, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_source_sync_now")))
	w.Await("sync now did not populate 2 open triage items", func() bool {
		items, err := store.ListTriageItems(proj.ID, false)
		return err == nil && len(items) == 2
	})
	w.Tester.KeyDown(ui.KeyEscape)
	w.Tester.KeyUp(ui.KeyEscape)
	w.Await("sources dialog did not close", func() bool { return sourcesDialog().W == 0 })

	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_contact_activity"), true))
	clickAssistantNamed(w, func() ui.Rect { return assistantMain(w) }, assistantTaskCatalog.In("en", "assistant_inbox_filter_feedback_count", "count", "2"))
	w.Await("triage items did not render under Feedback", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, "Fix webhook signature check") &&
			assistantColumnText(w, main, "Bump Go toolchain")
	})

	// Dismiss PR #45 from its detail; selecting a row shows its actions.
	selectAssistantInboxRow(w, "Bump Go toolchain")
	dismissBtn := awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_triage_dismiss"))
	w.Click(dismissBtn)
	w.Await("dismissing the pull request did not remove it from the open issues", func() bool {
		items, err := store.ListTriageItems(proj.ID, false)
		return err == nil && len(items) == 1 && !assistantColumnText(w, assistantMain(w), "Bump Go toolchain")
	})

	// Create a task from #123 in its detail -> promotes into board card with ExternalRef!
	selectAssistantInboxRow(w, "Fix webhook signature check")
	createBtn := awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_triage_create_task"))
	w.Click(createBtn)
	w.Await("promoting #123 did not create board card with ExternalRef", func() bool {
		cards, err := store.List()
		return err == nil && len(cards) == 1 && cards[0].ExternalRefs.Len() == 1 && cards[0].ExternalRefs.At(0).Key == "#123"
	})

	// 5. Switch to Project Board tab -> verify compact #123 chip renders on card -> open Task Modal -> verify External links!
	w.Click(awaitAssistantButton(w, "Board", true))
	chooseAssistantProjectFilter(w, proj.Name)
	w.Await("promoted card and #123 chip did not render on project board", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, "Fix webhook signature check") &&
			assistantColumnText(w, main, "#123")
	})

	// Open task modal by clicking card title.
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, "Fix webhook signature check"))
	modalBounds := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, "#T-1 Fix webhook signature check")
		return d.Bounds
	}
	w.Await("task modal did not display External links section with #123", func() bool {
		b := modalBounds()
		return b.W > 0 &&
			assistantColumnText(w, b, assistantTaskCatalog.In("en", "assistant_task_external_refs")) &&
			assistantColumnText(w, b, "#123") &&
			assistantColumnText(w, b, assistantTaskCatalog.In("en", "assistant_ext_github_issue"))
	})

	// 6. Move promoted card to Done -> triggers async two-way GitHub comment + close!
	cards, _ := store.List()
	callDesktopBoard[workitems.Item](t, w, "card_move", proj.ID, map[string]any{
		"item": cards[0].ID, "revision": cards[0].Revision, "status": workitems.Done,
	})
	w.Await("moving card to Done did not trigger GitHub comment and close", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ghComments) == 1 && strings.Contains(ghComments[0], "#T-1") &&
			len(ghClosedIssues) == 1 && strings.Contains(ghClosedIssues[0], `"closed"`)
	})

	// 7. Close task modal, flip upstream to 401 Unauthorized, and verify manual
	// Sync now surfaces the sanitized error in project settings (not a false success).
	w.Tester.KeyDown(ui.KeyEscape)
	w.Tester.KeyUp(ui.KeyEscape)
	w.Await("task modal did not close", func() bool { return modalBounds().W == 0 })

	mu.Lock()
	failPoll401 = true
	mu.Unlock()
	openAssistantProjectSettings(w, proj.Name)
	w.Await("project settings did not reopen", func() bool { return sourcesDialog().W > 0 })
	clickAssistantNamed(w, sourcesDialog, assistantTaskCatalog.In("en", "assistant_charter_tab_sources"))
	w.Click(scrollToAssistantControl(w, sourcesDialog, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_source_sync_now")))
	w.Await("failed Sync now did not surface HTTP 401 error in Sources dialog", func() bool {
		rect := sourcesDialog()
		if assistantColumnText(w, rect, "github API returned HTTP 401: Bad credentials") {
			return true
		}
		w.Tester.Scroll(rect.X+rect.W*2/3, rect.Y+rect.H/2, 0, 80)
		return false
	})
}

// Advanced settings share one scroll pane with the basic project fields.
func scrollToAssistantControl(w *support.Window, bounds func() ui.Rect, role ui.Role, label string) ui.AccessInfo {
	w.T.Helper()
	var previous ui.AccessInfo
	w.Await("no visible control "+label, func() bool {
		rect := bounds()
		row, ok := assistantColumnControl(w, rect, role, label)
		if ok && !row.Disabled && row.Bounds.Y+row.Bounds.H/2 > rect.Y+48 && row.Bounds.Y+row.Bounds.H/2 < rect.Y+rect.H-50 {
			settled := row.Bounds == previous.Bounds
			previous = row
			return settled
		}
		var dy float32 = 80
		for _, entry := range w.Tester.AccessAll() {
			if entry.Role == role && entry.Name == label && entry.Bounds.Y < rect.Y+48 {
				dy = -80
				break
			}
		}
		w.Tester.Scroll(rect.X+rect.W*2/3, rect.Y+rect.H/2, 0, dy)
		return false
	})
	return previous
}
