package mobile

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func threadTester(t *testing.T, index int) (*app, *ui.Tester) {
	t.Helper()
	a := newApp()
	t.Cleanup(a.reset)
	a.startDemo()
	if index < 0 {
		a.openThread(inbox.Chat{ProjectID: "atlas", Title: "Harbor API"})
	} else {
		a.openThread(a.overview.Chats[index])
	}
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	return a, v
}

func TestChatSettingsFollowFirstReceipt(t *testing.T) {
	a, v := threadTester(t, -1)
	th := a.thread
	th.sending = true
	a.changed()
	v.Frame()
	tap(t, v, "Chat settings")
	requests := i18n.T("chat_tasks_and_requests")
	if _, ok := testAccess(v, requests); ok || th.menu != "options" {
		t.Fatal("unexpected options for an unsent chat", v.Texts())
	}
	// The first receipt assigns an ID without replacing the thread.
	th.chat.ID, th.chat.Title, th.sending = "admitted", "New session", false
	a.overview.Chats = append(a.overview.Chats, th.chat)
	a.changed()
	v.Frame()
	if _, ok := testAccess(v, requests); !ok || !v.HasText(th.chat.Title) {
		t.Fatal("open settings did not gain session actions", v.Texts())
	}
	tap(t, v, requests)
	if a.page != details || a.thread != th {
		t.Fatal("session requests did not open for the admitted thread")
	}
	checkAppBindings(t, v)
}

func TestToolSummaryUsesTheDeviceLanguage(t *testing.T) {
	defer i18n.Set("en")
	m := inbox.Message{Running: true, Activity: []inbox.Activity{
		{Kind: "read", Count: 2}, {Kind: "command", Count: 1, Running: true},
		{Kind: "other", Count: 3, Warning: true},
	}}
	const english = "Read 2 files, ran 1 command, 3 tool calls"
	for _, tag := range []string{"en", "zh-CN", "en"} {
		i18n.Set(tag)
		summary, running, warning := toolActivity(m)
		if summary == "" || (summary == english) != (tag == "en") || !running || !warning {
			t.Fatalf("%s: unexpected tool summary %q, running=%v warning=%v", tag, summary, running, warning)
		}
	}
}

func TestChatHeaderUsesScopeBeforeSessionTitle(t *testing.T) {
	a, v := threadTester(t, 0)
	a.thread.items = nil
	ch := &a.overview.Chats[0]
	ch.Title = "Session title"
	ch.Pending = false
	for _, tc := range []struct {
		project, bot, want string
	}{
		{"atlas", "team:dev", "Harbor API"},
		{"", "team:dev", a.overview.Bots[0].Name},
		{"", "role:b", "Chen"},
		{"missing", "role:b", "Chen"},
		{"", "missing", ch.Title},
	} {
		ch.ProjectID, ch.BotID, ch.Group = tc.project, tc.bot, tc.bot == "team:dev"
		a.changed()
		v.Frame()
		if r, ok := v.Find(tc.want); !ok || r.Y < 48 || r.Y+r.H > 48+56 {
			t.Fatalf("project=%q bot=%q: expected header %q, got %v", tc.project, tc.bot, tc.want, v.Texts())
		}
	}
}

func TestChatReplyAlignsWithSenderAcrossAgents(t *testing.T) {
	a, v := threadTester(t, 0)
	a.overview.Chats[0].Pending = false
	a.thread.items = []inbox.Message{
		{ID: "prompt", Turn: "t", User: true, Text: "Question"},
		{ID: "first", Turn: "t", Author: "Zhou", Text: "First"},
		{ID: "second", Turn: "t", Author: "Zhou", Text: "Second"},
		{ID: "third", Turn: "t", Author: "Tang", Text: "Third"},
	}
	a.changed()
	testResize(v, 320, 680)
	v.Frame()
	find := func(text string) ui.Rect {
		t.Helper()
		r, ok := v.Find(text)
		if !ok {
			t.Fatalf("missing %q: %v", text, v.Texts())
		}
		return r
	}
	if r := find("Question"); r.X+r.W != 320-17 {
		t.Fatalf("outgoing bubble not right aligned: %v", r)
	}
	for _, pair := range [][2]string{{"Zhou", "First"}, {"Tang", "Third"}} {
		name, body := find(pair[0]), find(pair[1])
		// Both the 26-point avatar and the bubble start at the list gutter.
		if name.X-26-7 != 17 || body.X-14 != 17 || body.Y <= name.Y+name.H {
			t.Fatalf("%s: sender and bubble misaligned: %v %v", pair[0], name, body)
		}
	}
	if second := find("Second"); second.X != find("First").X || second.Y >= find("Tang").Y {
		t.Fatalf("joined bubble moved out of the first reply: %v", second)
	}
	count := 0
	for _, text := range v.Texts() {
		if text == "Zhou" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("same author and turn rendered %d headers", count)
	}
}

func TestRequestCardFollowsSender(t *testing.T) {
	a, v := threadTester(t, 0)
	check := func(heading string) {
		t.Helper()
		name, named := v.Find("Chen")
		title, shown := v.Find(heading)
		// The name is centered beside a 26-point avatar, then a 5-point gap and 14-point card inset.
		if gap := title.Y - (name.Y + name.H/2); !named || !shown || gap < 31 || gap > 33 {
			t.Fatalf("%s separated from sender: name=%v title=%v gap=%v", heading, name, title, gap)
		}
	}
	check("Reply requested")
	tap(t, v, "View question")
	tap(t, v, "Cancel request")
	tap(t, v, "Back")
	a.thread.items[len(a.thread.items)-1].Text = ""
	a.changed()
	v.Frame()
	check("Needs your input")
}

func TestDirectoryQuickAccessNeedsExplicitConfirmation(t *testing.T) {
	for _, index := range []int{0, 1} {
		a, v := threadTester(t, index)
		a.overview.Defaults["permission"] = "full"
		a.changed()
		tap(t, v, "More actions")
		tap(t, v, "Permissions, Ask first")
		if v.HasText("Project access") || !v.HasText("Smart approval") {
			t.Fatal("invalid directory options", v.Texts())
		}
		tap(t, v, "Full access")
		tap(t, v, "Cancel")
		if a.thread.config != nil || a.thread.menu != "attach" {
			t.Fatal("cancel modified the contact or closed the tray")
		}
		tap(t, v, "Permissions, Ask first")
		tap(t, v, "Full access")
		tap(t, v, "Confirm")
		if a.thread.config["permission"] != "full" || a.thread.menu != "attach" {
			t.Fatal("confirmed permission not applied")
		}
		if _, banner := v.Find("Full access"); banner || v.HasText("Restore Ask first") {
			t.Fatal("elevated access added a persistent banner to the composer")
		}
		tap(t, v, "Permissions, Full access")
		tap(t, v, "Ask first")
		if a.thread.config["permission"] != "ask" || a.overview.Defaults["permission"] != "full" {
			t.Fatal("reset modified the host default or left the discussion elevated")
		}
	}
}

func TestUnknownDiscussionCannotEscalate(t *testing.T) {
	a, _ := threadTester(t, 1)
	a.demo = nil
	a.overview.Defaults["permission"] = "full"
	a.openConfiguration("permission")
	if a.thread.cfg != nil || a.thread.menu != "" {
		t.Fatal("unknown binding opened permissions")
	}
	a.configure()
	if a.thread.cfg.value["permission"] != "ask" {
		t.Fatal("workspace default leaked into contact")
	}
}

func TestProjectConfigurationChoosesOnlyItsOwnWorktree(t *testing.T) {
	a, v := threadTester(t, -1)
	a.overview.Worktrees = []wire.Object{
		{"id": "main", "project": "atlas", "branch": "main", "main": true},
		{"id": "branch", "project": "atlas", "branch": "fix/login", "name": "login-ui"},
		{"id": "secret", "project": "lumen", "branch": "other/project"},
	}
	a.overview.Projects[0]["worktree"] = "main"
	a.changed()
	tap(t, v, "Chat settings")
	tap(t, v, "Model and permissions")
	tap(t, v, "Worktree")
	if v.HasText("other/project") {
		t.Fatal("worktree leaked between projects")
	}
	tap(t, v, "fix/login")
	tap(t, v, "Mode")
	tap(t, v, "Plan")
	tap(t, v, "Permissions")
	tap(t, v, "Full access")
	tap(t, v, "Cancel")
	if a.thread.cfg.value["permission"] != "ask" || a.thread.config != nil {
		t.Fatal("cancel saved the new permissions")
	}
	tap(t, v, "Permissions")
	tap(t, v, "Project access")
	tap(t, v, "Reasoning")
	tap(t, v, "high")
	tap(t, v, "Save")
	cfg := a.thread.config
	if a.thread.worktree != "branch" || cfg["permission"] != "project" || cfg["effort"] != "high" || cfg["mode"] != "plan" || a.canRunLong(a.currentChat()) {
		t.Fatal("inconsistent configuration", a.thread.worktree, cfg)
	}
	a.openThread(a.overview.Chats[2])
	a.configure()
	a.changed()
	v.Frame()
	if v.HasText("Worktree") || len(a.thread.cfg.worktrees(a.overview)) != 0 {
		t.Fatal("existing conversation offered a worktree change")
	}
}

func TestHostModelPreservesUnrelatedSettings(t *testing.T) {
	a, v := threadTester(t, 2)
	a.thread.config = maps.Clone(a.overview.Defaults)
	cfg := a.thread.config
	cfg["permission"], cfg["mode"], cfg["model"] = "smart", "plan", "gpt-5.4-mini"
	cfg["options"] = wire.Object{"retain": "yes"}
	a.overview.Providers = append(a.overview.Providers,
		wire.Object{"id": "off", "enabled": false, "models": []wire.Object{{"id": "hidden-provider"}}},
		wire.Object{"id": "on", "enabled": true, "models": []wire.Object{{"id": "hidden-model", "enabled": false}}})
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	if v.HasText("hidden-provider") || v.HasText("hidden-model") {
		t.Fatal("disabled models in quick picker")
	}
	tap(t, v, "Host default")
	cfg = a.thread.config
	if cfg["model"] != a.overview.Defaults["model"] || cfg["permission"] != "smart" || cfg["mode"] != "plan" || cfg["options"].(wire.Object)["retain"] != "yes" {
		t.Fatal("model change clobbered the conversation", cfg)
	}
}

func TestQueuedMessageRequiresInterruptConfirmation(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	active := th.active()
	th.items = append(th.items, inbox.Message{ID: "queued", User: true, Turn: "later", Text: "One more detail", Queued: true, QueueItem: wire.Object{"revision": 2}})
	a.changed()
	v.Frame()
	tap(t, v, "Queue 1")
	tap(t, v, "Manage queued message")
	if !v.HasText("Guide current task") || !v.HasText("Withdraw") {
		t.Fatal("incomplete queue actions", v.Texts())
	}
	tap(t, v, "Send now")
	if !th.confirmSend || !v.HasText("Sending now interrupts the active task") || th.active() != active {
		t.Fatal("send interrupted without consent")
	}
	tap(t, v, "Cancel")
	if th.confirmSend || th.menu != "queue" || th.active() != active {
		t.Fatal("cancel did not return to the queue")
	}
	tap(t, v, "Send now")
	th.items[len(th.items)-1].QueueItem = wire.Object{"revision": 3}
	a.changed()
	v.Frame()
	if th.confirmSend {
		t.Fatal("new queue revision reused the previous confirmation")
	}
	tap(t, v, "Send now")
	th.stopSampleTurn(active)
	a.changed()
	v.Frame()
	if th.confirmSend || v.HasText("Guide current task") {
		t.Fatal("an idle chat reused the active task confirmation")
	}
	tap(t, v, "Send now")
	if !v.HasText("Send this queued message now") || v.HasText("Sending now interrupts the active task") {
		t.Fatal("an idle chat warned about an unrelated interruption")
	}
	tap(t, v, "Cancel")
	th.items[len(th.items)-2].Running = true
	th.stopped = ""
	th.items = th.items[:len(th.items)-1]
	a.changed()
	v.Frame()
	v.Advance(320 * time.Millisecond)
	if !v.HasText("No longer queued") || v.HasText("Send now") {
		t.Fatal("stale queue command", v.Texts())
	}
	// The drag handle is an accessible button whose sheet receives the press.
	close, ok := v.AccessByRole(ui.RoleButton, "Close")
	if !ok || close.Offscreen || close.Bounds.W <= 0 || close.Bounds.H <= 0 {
		t.Fatal("missing queue close handle", v.Texts())
	}
	testClickAt(v, close.Bounds.X+close.Bounds.W/2, close.Bounds.Y+close.Bounds.H/2)
	if th.menu != "" {
		t.Fatal("queue close handle did not dismiss the sheet")
	}
	tap(t, v, "Stop")
	if th.stopped != active || th.active() != "" || !v.HasText("Stopped, progress kept") {
		t.Fatal("missing stop state", v.Texts())
	}
}

func TestChatKeyboardKeepsActionsAboveSmallIME(t *testing.T) {
	a, _ := threadTester(t, 1)
	a.thread.files = []inbox.Attachment{sampleAttachment("files")}
	a.thread.config = maps.Clone(a.overview.Defaults)
	a.thread.config["permission"] = "full"
	a.toggleLong()
	v := newTester(t, a.view, 320, 620)
	v.SetInsets(48, 0, 34, 0)
	tap(t, v, "Queue a message")
	v.SetInsets(48, 0, 276, 0)
	const draft = "Small phone\nSign in\nConfirm account\nFocus the input\nOpen keyboard"
	v.Type(draft)
	v.Advance(300 * time.Millisecond)
	for _, action := range []string{"Send", "Permissions, Full access", "Disable long tasks"} {
		r, ok := v.Find(action)
		if !ok || r.Y+r.H > 620-276 || r.Y < 48 {
			t.Fatalf("%q hidden by keyboard: %+v", action, r)
		}
	}
	before, active := len(a.thread.items), a.thread.active()
	tap(t, v, "Send")
	if len(a.thread.items) != before+1 || a.thread.active() != active {
		t.Fatal("sending should queue the message behind the active task")
	}
	message := a.thread.items[before]
	if !message.Queued || message.Text != draft || len(message.Files) != 1 {
		t.Fatal("collapsed input lost the queued text or staged attachment")
	}
}

func TestMentionPickerFitsThreeContactsAndPreservesDraft(t *testing.T) {
	a, _ := threadTester(t, 0)
	a.thread.draft = "Hi @"
	v := newTester(t, a.view, 320, 620)
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	r, ok := v.Find("Zhou")
	if !ok || r.X+r.W > 320 {
		t.Fatal("third participant is clipped", r)
	}
	tap(t, v, "Zhou")
	if a.thread.draft != "Hi @Zhou " || len(a.thread.mentions) != 1 || a.thread.mentions[0].ID != "role:d" {
		t.Fatal("wrong mention or draft", a.thread.draft)
	}
}

func TestChatMenuSearchRenameAndArchive(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.draft = "Unfinished idea"
	th.older = true
	for i := range 160 {
		id := fmt.Sprintf("item-%03d", i)
		th.items = append(th.items, inbox.Message{ID: id, Text: id, Turn: id, User: true})
	}
	a.changed()
	v.Frame()
	tap(t, v, "Chat settings")
	tap(t, v, "Search this chat")
	tap(t, v, "Find messages")
	v.Type("ITEM-014")
	tap(t, v, "item-014")
	if _, visible := v.Find("item-014"); !visible || th.menu != "" || th.draft != "Unfinished idea" {
		t.Fatal("search did not return to the matching row", v.Texts())
	}
	tap(t, v, "Chat settings")
	tap(t, v, "Rename chat")
	th.edit = "  Login checks  "
	a.changed()
	v.Frame()
	tap(t, v, "Save")
	if a.currentChat().Title != "Login checks" || th.menu != "options" {
		t.Fatal("rename did not return to chat settings", v.Texts())
	}
	tap(t, v, "Archive chat")
	tap(t, v, "Cancel")
	if th.menu != "options" || a.currentChat().Title != "Login checks" {
		t.Fatal("cancel closed or archived the chat")
	}
	tap(t, v, "Archive chat")
	tap(t, v, "Archive")
	if a.page != home || a.thread != nil || a.overview.Archived[len(a.overview.Archived)-1].ID != th.chat.ID {
		t.Fatal("archive did not return to the inbox")
	}
}

func TestChatMenuRenameKeepsComposition(t *testing.T) {
	a, v := threadTester(t, 2)
	a.overview.Chats[2].Title = ""
	a.changed()
	tap(t, v, "Chat settings")
	tap(t, v, "Rename chat")
	field, ok := v.AccessByRole(ui.RoleTextField, "Chat name")
	if !ok || field.Offscreen {
		t.Fatal("missing rename editor", v.Texts())
	}
	testClickAt(v, field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	v.Type("Login ")
	if a.thread.edit != "Login " {
		t.Fatal("rename editor did not accept the initial text", v.Texts())
	}
	v.Compose("jiancha", 7)
	tap(t, v, "Save")
	if a.thread.menu != "rename" || a.thread.issue != "" || a.currentChat().Title != "" {
		t.Fatal("rename submitted before composition finished")
	}
	v.Type("checks")
	tap(t, v, "Save")
	if a.thread.menu != "options" || a.currentChat().Title != "Login checks" {
		t.Fatal("rename lost the committed text or keyboard focus", v.Texts())
	}
}

func TestDemoQueuePreservesTheActiveTurnUntilConfirmed(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	active := th.active()
	before := len(th.items)
	enqueue := func(text string) {
		t.Helper()
		th.draft = text
		a.submit("")
		a.changed()
		v.Frame()
		tap(t, v, "Queue 1")
		tap(t, v, "Manage queued message")
	}
	enqueue("withdraw")
	tap(t, v, "Withdraw")
	if len(th.items) != before || th.active() != active {
		t.Fatal("withdrawing changed the active turn")
	}
	enqueue("guide")
	tap(t, v, "Guide current task")
	if len(th.items) != before+2 || th.active() != active || th.items[before].Queued || th.items[before].Text != "guide" {
		t.Fatal("guidance did not reach the same running task")
	}
	enqueue("interrupt")
	th.draft = "next draft"
	a.changed()
	tap(t, v, "Send now")
	if th.active() != active || !th.confirmSend {
		t.Fatal("queued input interrupted before confirmation")
	}
	action, ok := v.AccessByRole(ui.RoleButton, "Send now")
	if !ok || action.Offscreen {
		t.Fatal("confirmation button unavailable", v.Texts())
	}
	testClickAt(v, action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	v.Advance(320 * time.Millisecond)
	if th.active() != "" || th.stopped != active || th.draft != "next draft" || a.currentChat().Running || th.menu != "" {
		t.Fatalf("unexpected interruption state: active %q, stopped %q, draft %q, running %t, menu %q", th.active(), th.stopped, th.draft, a.currentChat().Running, th.menu)
	}
	if len(th.items) != before+4 || th.items[before+2].Text != "interrupt" || th.items[before+2].Queued {
		t.Fatal("wrong queued item sent")
	}
}

func TestModelSheetFollowsHostAndKeepsBudgetValues(t *testing.T) {
	a, v := threadTester(t, -1)
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	if !v.HasText("Host default") {
		t.Fatal(v.Texts())
	}
	snapshot := a.overview
	budget := wire.Object{"budget": 4096}
	models := []any{wire.Object{"id": "studio-model", "efforts": []any{"default", budget, "high", "persistent", wire.Object{"budget": 4096.0}}}}
	for i := 0; i < 600; i++ {
		models = append(models, wire.Object{"id": fmt.Sprintf("offscreen-%d", i)})
	}
	snapshot.Providers = []wire.Object{{"id": "studio", "enabled": true, "models": models}}
	a.applyOverview(snapshot)
	a.changed()
	v.Frame()
	if v.HasText("Host default") || v.HasText("offscreen-599") || !v.HasText("studio-model") {
		t.Fatal("picker was stale or eagerly rendered the entire catalog", v.Texts())
	}
	tap(t, v, "studio-model")
	a.configure()
	a.changed()
	v.Frame()
	tap(t, v, "Reasoning")
	count := 0
	for _, c := range v.AccessAll() {
		if c.Role == ui.RoleButton && c.Name == "4096" {
			count++
		}
	}
	if v.HasText("persistent") || count != 1 {
		t.Fatal(v.Texts())
	}
	tap(t, v, "4096")
	tap(t, v, "Save")
	cfg := a.thread.config
	if cfg["provider"] != "studio" || cfg["model"] != "studio-model" || wire.Encode(cfg["effort"]) != wire.Encode(budget) {
		t.Fatal("invalid effort payload", cfg)
	}
	a.configure()
	a.changed()
	v.Frame()
	if !v.HasText("4096") {
		t.Fatal("budget not shown", v.Texts())
	}
	tap(t, v, "Reasoning")
	if item, ok := v.AccessByRole(ui.RoleButton, "4096"); !ok || !item.Checked {
		t.Fatal("missing budget selection")
	}
	tap(t, v, "Default")
	tap(t, v, "Save")
	if a.thread.config["effort"] != "default" {
		t.Fatal("could not clear budget")
	}
}

func TestLandscapeInputAndSheetStayInsideTheSafeArea(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.enterCode()
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 300, 0)
	v.Frame()
	testResize(v, 844, 390)
	v.SetInsets(0, 48, 188, 48)
	v.Frame()
	v.Advance(time.Second)
	field, ok := v.AccessByRole(ui.RoleTextField, "Six digits")
	if !ok || field.Offscreen || field.Bounds.H < 44 || field.Bounds.Y+field.Bounds.H > 202 {
		t.Fatalf("pairing input obscured in landscape: %v %v", field.Bounds, v.Texts())
	}
	v.Type(wire.DemoPIN)
	if a.demo == nil {
		t.Fatal("pairing lost focus on rotation")
	}
	testResize(v, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	a.openThread(a.overview.Chats[1])
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	testResize(v, 844, 390)
	v.SetInsets(0, 48, 21, 48)
	// Check the minimum hit targets after the drawer settles at its new stop.
	v.Advance(time.Second)
	for _, name := range []string{"Close", "Host default", "Model and permissions"} {
		button, ok := v.AccessByRole(ui.RoleButton, name)
		r := button.Bounds
		if !ok || button.Offscreen || r.X < 48 || r.X+r.W > 844-48 || r.Y < 0 || r.Y+r.H > 369 || r.H < 44 {
			t.Fatalf("sheet action %s not reachable: %v %v", name, r, v.Texts())
		}
	}
}

func TestDraftActionsSurviveLandscapeKeyboardAndAttachments(t *testing.T) {
	for _, test := range []struct {
		width, height     int
		top, side, bottom float32
	}{{844, 390, 0, 48, 188}, {720, 320, 0, 48, 168}, {320, 580, 48, 0, 312}} {
		a, v := threadTester(t, 0)
		th := a.thread
		th.files = []inbox.Attachment{sampleAttachment("files"), sampleAttachment("photos")}
		a.changed()
		tap(t, v, "Message")
		v.Type("Review @")
		testResize(v, test.width, test.height)
		v.SetInsets(test.top, test.side, test.bottom, test.side)
		check := func(names ...string) {
			t.Helper()
			for range 4 {
				v.Advance(150 * time.Millisecond)
			}
			for _, name := range append(names, "Send", "More actions") {
				item, ok := v.AccessByRole(ui.RoleButton, name)
				r := item.Bounds
				if !ok || item.Offscreen || r.H < 44 || r.W < 44 || r.Y+r.H > float32(test.height)-test.bottom || r.Y < test.top {
					t.Fatalf("%+v: %s clipped at %v", test, name, r)
				}
			}
		}
		check("Tang")
		tap(t, v, "Tang")
		if th.draft != "Review @Tang " || len(th.files) != 2 || len(th.mentions) != 1 {
			t.Fatalf("draft lost during rotation: %q", th.draft)
		}
		check("Remove Release checklist.md")
		tap(t, v, "More actions")
		check("Photos")
		tap(t, v, "More actions")
		th.issue = "The computer may have already received this message. Check the latest conversation before trying again"
		a.changed()
		check()
		th.issue = ""
		a.changed()
		tap(t, v, "Remove Release checklist.md")
		if len(th.files) != 1 || th.draft != "Review @Tang " {
			t.Fatal("attachment removal changed the draft")
		}
	}
}

func TestConversationShowsOutcomeRetryAndPublication(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.config = wire.Object{"permission": "full"}
	th.older = true
	th.items = []inbox.Message{
		{ID: "a", Turn: "t", Activity: []inbox.Activity{{Kind: "load_skill", Count: 1, Skill: "brief:brief"}}},
		{ID: "b", Turn: "t", Text: "Partial response", Deliveries: []inbox.Publication{{Session: th.chat.ID, Turn: "t", Path: "guide.md", Name: "guide.md", Worktree: "tree", Size: 120}}},
		{ID: "c", Turn: "t", Retry: &inbox.Retry{Attempt: 1, Limit: 1}},
		{ID: "d", Turn: "t", Text: "The model is temporarily unavailable (HTTP 409)", Result: &inbox.TurnResult{Status: "failed", Kind: "model_request", Code: "unavailable", ElapsedMS: 4055}},
		{ID: "e", Turn: "u", Result: &inbox.TurnResult{Status: "cancelled", ElapsedMS: 254000}},
	}
	a.changed()
	v.Frame()
	for _, text := range []string{"guide.md", "Retry request 1/1", "Failed 4s", "Model request failed", "unavailable", th.items[3].Text, "Stopped 4m14s"} {
		if !v.HasText(text) {
			t.Errorf("missing %q in %v", text, v.Texts())
		}
	}
	for _, text := range []string{"Restore project permissions", "Full access", "Load earlier messages", "Executed"} {
		if v.HasText(text) {
			t.Errorf("unexpected row %q", text)
		}
	}
	tap(t, v, "Chat settings")
	tap(t, v, "Artifacts")
	if !v.HasText("guide.md") {
		t.Fatal("published item missing from session")
	}
	tap(t, v, "Back")
	if th.menu != "options" {
		t.Fatalf("returned to %q", th.menu)
	}
}

func TestLongActivityHasOneTextColumn(t *testing.T) {
	a, v := threadTester(t, 2)
	testResize(v, 320, 680)
	m := inbox.Message{ID: "a", Turn: "t", Activity: []inbox.Activity{{Kind: "search", Count: 7}, {Kind: "read", Count: 5}, {Kind: "command", Count: 2}, {Kind: "other", Count: 5}}}
	a.thread.items = []inbox.Message{m}
	a.changed()
	v.Frame()
	title, _, _ := toolActivity(m)
	if r, ok := v.Find(title); !ok || r.H > 41 || r.H < 30 || r.X+r.W > 320 {
		t.Fatalf("action columns %v %q %v", r, title, v.Texts())
	}
}

func TestResizableWindowKeepsDraftAndCentersContent(t *testing.T) {
	a := newApp()
	defer a.reset()
	v := newTester(t, a.view, 1194, 834)
	v.SetInsets(28, 0, 24, 0)
	v.Advance(time.Second)
	button, ok := v.AccessByRole(ui.RoleButton, "Enter pairing code")
	if !ok || button.Bounds.W > 520 || button.Bounds.X*2+button.Bounds.W != 1194 {
		t.Fatalf("unexpected tablet pairing target: %v", button.Bounds)
	}
	a.startDemo()
	a.openThread(inbox.Chat{ProjectID: "atlas", Title: "Harbor API"})
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	tap(t, v, "Message")
	v.Type("Draft")
	for _, size := range [][2]int{{1280, 800}, {736, 810}, {344, 684}, {834, 1194}} {
		testResize(v, size[0], size[1])
		v.SetInsets(28, 0, 280, 0)
		v.Advance(time.Second)
		more, left := v.AccessByRole(ui.RoleButton, "More actions")
		send, right := v.AccessByRole(ui.RoleButton, "Send")
		margin := float32(max(0, size[0]-760)) / 2
		if !left || !right || more.Offscreen || send.Offscreen || more.Bounds.X < margin ||
			send.Bounds.X+send.Bounds.W > float32(size[0])-margin || send.Bounds.Y+send.Bounds.H > float32(size[1]-280) {
			t.Fatalf("composer outside reading column at %v: %v %v", size, more.Bounds, send.Bounds)
		}
		v.Type("!")
	}
	if a.thread.draft != "Draft!!!!" {
		t.Fatalf("lost the focused draft during resize: %q", a.thread.draft)
	}
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	sheet, ok := v.AccessByRole(ui.RoleDialog, "Switch model")
	if !ok || sheet.Bounds.W != 760 || sheet.Bounds.X != 37 {
		t.Fatalf("model sheet did not follow the tablet window: %v", sheet.Bounds)
	}
	testClickAt(v, 10, 90)
	v.Advance(time.Second)
	if v.HasText("Host default") || a.thread.draft != "Draft!!!!" {
		t.Fatal("the side scrim did not dismiss only the sheet")
	}
}

func TestModelPickerFitsWideKeyboardAndPreservesFilter(t *testing.T) {
	for _, quick := range []bool{true, false} {
		a, v := threadTester(t, -1)
		if quick {
			a.openConfiguration("model")
			a.changed()
		} else {
			a.configure()
			a.changed()
			v.Frame()
			tap(t, v, "Model")
		}
		v.Frame()
		v.Advance(time.Second)
		tap(t, v, "Search models")
		v.Type("mi")
		a.applyOverview(a.overview)
		a.changed()
		v.Frame()
		if a.thread.cfg.models == nil {
			t.Fatal("equal overview left the catalog invalidated")
		}
		testResize(v, 914, 411)
		v.SetInsets(30, 48, 222, 48)
		v.Advance(time.Second)
		v.Type("ni")
		v.Frame()
		v.Advance(time.Second)
		if !v.HasText("mini") || v.HasText("Host default") || !v.HasText("OpenAI") {
			t.Fatalf("unexpected filtered models after rotation (quick=%v): %v", quick, v.Texts())
		}
		for _, name := range []string{"gpt-5.4-mini", "Close", "Clear search"} {
			el, ok := v.AccessByRole(ui.RoleButton, name)
			r := el.Bounds
			if !ok || el.Offscreen || r.X < 47 || r.Y < 29 || r.X+r.W > 867 || r.Y+r.H > 190 || r.W < 40 || r.H < 40 {
				t.Errorf("clipped %s (quick=%v): %v", name, quick, r)
			}
		}
		v.SetInsets(30, 48, 0, 48)
		v.Advance(time.Second)
		if !v.HasText("mini") || v.HasText("Host default") {
			t.Fatalf("lost query on keyboard dismissal: %v", v.Texts())
		}
		tap(t, v, "gpt-5.4-mini")
		if !quick {
			tap(t, v, "Save")
		}
		if a.configFor(a.currentChat())["model"] != "gpt-5.4-mini" {
			t.Fatal("wrong selected model")
		}
	}
}

func TestRemoteLongTaskModeAfterStop(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	a.demo = nil
	a.overview.Connected = true
	th.opening = true
	mode := inbox.TaskMode{Turn: "desktop", Sequence: 12, Long: true}
	timeline := inbox.Timeline{Connected: true, LastTask: mode, Items: []inbox.Message{{ID: "run", Turn: "desktop", Running: true, LongTask: true}}}
	th.applyTimeline(timeline)
	a.changed()
	v.Frame()
	if !v.HasText("Thinking") || v.HasText("Disable long tasks") || v.HasText("Long task running") {
		t.Fatal(v.Texts())
	}
	th.stopped = "desktop"
	timeline.Items = []inbox.Message{{ID: "last", Turn: "desktop", Text: "Partial reply"}}
	th.applyTimeline(timeline)
	a.changed()
	v.Frame()
	if v.HasText("Disable long tasks") || v.HasText("Long tasks on") || v.HasText("Thinking") || a.long || !a.longEnabled(a.currentChat()) {
		t.Fatalf("lost mode or changed the profile on stop: %v", v.Texts())
	}
	tap(t, v, "Message")
	tap(t, v, "Disable long tasks")
	th.applyTimeline(timeline)
	if a.longEnabled(a.currentChat()) {
		t.Fatal("snapshot replay overwrote manual choice")
	}
	timeline.LastTask = inbox.TaskMode{Turn: "again", Sequence: 13, Long: true}
	th.applyTimeline(timeline)
	if !a.longEnabled(a.currentChat()) {
		t.Fatal("new host turn did not supersede old draft preference")
	}
	ch := a.currentChat()
	ch.LastTask = inbox.TaskMode{Turn: "normal", Sequence: 14}
	if a.longEnabled(ch) {
		t.Fatal("older transcript superseded a newer normal turn")
	}
}

func TestChatOpensAtNewestThenKeepsHistoryPosition(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.opening = true
	th.items = nil
	history := func(start, end int) []inbox.Message {
		var items []inbox.Message
		for i := start; i < end; i++ {
			id := fmt.Sprintf("row-%d", i)
			items = append(items, inbox.Message{ID: id, Turn: id, Text: id, User: true})
		}
		return items
	}
	assertBottom := func(last string) {
		t.Helper()
		v.Frame()
		v.Advance(300 * time.Millisecond)
		r, ok := v.Find(last)
		if !ok || r.Y+r.H > 844 || !th.scroll.AtEnd() {
			t.Fatalf("latest %s is not visible: %v, %v", last, r, v.Texts())
		}
	}
	th.applyTimeline(inbox.Timeline{Items: history(0, 100)})
	a.changed()
	assertBottom("row-99")
	th.applyTimeline(inbox.Timeline{Connected: true, Items: history(1000, 1050)})
	a.changed()
	assertBottom("row-1049")
	testScroll(v, 150, 400, 0, -410)
	v.Advance(400 * time.Millisecond)
	first, _ := th.scroll.Visible()
	if th.scroll.AtEnd() || first <= 0 {
		t.Fatal("could not scroll back")
	}
	anchor := th.items[first+1].Text
	before, ok := v.Find(anchor)
	th.applyTimeline(inbox.Timeline{Connected: true, Items: history(980, 1051)})
	a.changed()
	v.Frame()
	v.Advance(400 * time.Millisecond)
	after, found := v.Find(anchor)
	if !ok || !found || before.Y != after.Y || th.scroll.AtEnd() {
		t.Fatalf("history moved %q %v -> %v", anchor, before, after)
	}
}

func TestThinkingFollowsReplyPhase(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	m := inbox.Message{Turn: "turn", ID: "status", Running: true}
	check := func(want bool) {
		t.Helper()
		th.items = []inbox.Message{m}
		a.changed()
		v.Frame()
		if v.HasText("Thinking") != want {
			t.Fatalf("want thinking=%t: %v", want, v.Texts())
		}
	}
	check(true)
	m.Text = "Partial"
	check(false)
	th.thinkingTurn = m.Turn
	check(true)
	m.Activity = []inbox.Activity{{Kind: "read", Count: 1, Running: true}}
	check(false)
	m.Activity = nil
	th.stopped = m.Turn
	check(false)
	th.stopped = ""
	m.Running = false
	check(false)
}

func TestChatRotatedOnAnotherClientBecomesReadOnly(t *testing.T) {
	a, v := threadTester(t, 0)
	old := a.thread.chat
	old.ReadOnly = true
	next := a.overview
	next.Archived = []inbox.Chat{old}
	next.Chats = next.Chats[1:]
	a.thread.menu = "options"
	a.applyOverview(next)
	a.changed()
	v.Frame()
	if !v.HasText(i18n.T("chat_read_only")) || a.thread.menu != "" || !a.currentChat().ReadOnly {
		t.Fatalf("expected read-only transcript: %v", v.Texts())
	}
	if _, ok := testAccess(v, i18n.T("chat_settings")); ok {
		t.Fatal("history offers editable chat settings")
	}
	before := len(a.thread.items)
	a.thread.draft = "Not sent"
	a.submit("")
	if len(a.thread.items) != before || a.thread.draft != "Not sent" {
		t.Fatal("history accepted an outgoing message")
	}
	a.restore(old)
	if len(a.overview.Archived) != 1 {
		t.Fatal("restored contact history")
	}
}

func TestCompactComposerControlsAndAlignment(t *testing.T) {
	defer i18n.Set("en")
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.Set(lang)
		for _, index := range []int{1, 2} {
			a, v := threadTester(t, index)
			testResize(v, 320, 620)
			v.Advance(time.Second)
			hint, action := i18n.T("common_message"), i18n.T("composer_send")
			if index == 1 {
				hint, action = i18n.T("composer_queue_a_message"), i18n.T("composer_stop")
			}
			field, ok := v.Find(hint)
			left, hasLeft := v.Find(i18n.T("common_more_actions"))
			right, hasRight := v.Find(action)
			if !ok || !hasLeft || !hasRight || field.Y+field.H/2 != left.Y+left.H/2 || field.Y+field.H/2 != right.Y+right.H/2 || field.X-left.X-left.W > 6 || field.X < left.X+left.W {
				t.Fatalf("%s compact input %+v should line up with %+v and %+v: %v", lang, field, left, right, v.Texts())
			}
			if v.HasText(i18n.T("common_enable_long_tasks")) || v.HasText(i18n.T("common_disable_long_tasks")) {
				t.Fatal("long task control visible before expansion")
			}
			tap(t, v, hint)
			if !v.HasText(i18n.T("common_enable_long_tasks")) {
				t.Fatalf("missing expanded clock: %v", v.Texts())
			}
			v.Type("Hello")
			v.Advance(time.Second)
			field, ok = v.Find(hint)
			caret, active := v.TextCaret()
			if !ok || !active || caret.Y+caret.H/2 != field.Y+field.H/2 {
				t.Fatalf("caret %+v not centered in %+v", caret, field)
			}
			a.reset()
		}
	}
}
