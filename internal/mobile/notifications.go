package mobile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	sdk "github.com/sailry/sailry-harness/sdk/mobile"
)

// Notices come from the controller's inbox, merged by the host observation.
// A first read is a baseline, including after switching computers. Do not
// turn a reconnect, history page or repeated snapshot into a new alert.
type notificationState struct {
	enabled, requesting, reading, dirty, denied bool
	askOnConnect                                bool
	last                                        string
	seen                                        map[string]bool
	toast, tapped                               string
	ctx                                         context.Context
	cancel                                      context.CancelFunc
}

func (n *notificationState) reset() {
	if n.cancel != nil {
		n.cancel()
	}
	*n = notificationState{enabled: n.enabled, askOnConnect: n.askOnConnect}
}

func (a *app) toggleNotifications() {
	n := &a.alerts
	if n.requesting || a.demo != nil || a.controller == nil {
		return
	}
	if n.enabled {
		if err := preferences.Set("notifications", false); err != nil {
			a.notice = i18n.T("notifications_save_failed")
			return
		}
		n.reset()
		n.enabled = false
		a.notice = ""
		mygo.ClearNotifications()
		return
	}
	n.askOnConnect = false
	n.requesting = true
	host := a.host
	go func() {
		status, err := permissionflow.Request(host, permissionflow.Notifications)
		a.post(host, func() {
			n.requesting = false
			if err != nil || status != permissionflow.Granted {
				// A declined prompt is a choice. Reconnecting must not ask again.
				if err == nil {
					if saveErr := preferences.Set("notifications", false); saveErr != nil {
						n.toast = i18n.T("notifications_save_failed")
						return
					}
				}
				if a.page == home && a.tab == 3 {
					a.notice, n.denied = "", true
				} else {
					n.toast = i18n.T("home_notification_hint")
				}
				return
			}
			if err := preferences.Set("notifications", true); err != nil {
				a.notice = i18n.T("notifications_save_failed")
				return
			}
			n.enabled = true
			a.notice = ""
			a.onNotices(a.overview)
		})
	}()
}

// System notifications contain no chat text, project paths or computer names.
// The opaque identifier is matched only against authenticated sessions.
func alertID(peer, chat string) string {
	sum := sha256.Sum256([]byte(peer + "\x00" + chat))
	return "chat-" + hex.EncodeToString(sum[:16])
}

func (a *app) openNotification(id string) {
	if !a.alerts.enabled || a.demo != nil || len(id) != 37 || !strings.HasPrefix(id, "chat-") {
		return
	}
	a.alerts.tapped = id
	a.routeNotification()
}

func (a *app) routeNotification() {
	if a.alerts.tapped == "" || !a.overview.Connected || a.address == nil {
		return
	}
	ch, found := notificationChat(a.overview, wire.RouteKey(a.address), a.alerts.tapped)
	if !found {
		return
	}
	a.alerts.tapped = ""
	if a.page != home && (a.page != chat || a.thread == nil || a.thread.menu != "") {
		return
	}
	a.tab, a.filter, a.searching, a.query = 0, 0, false, ""
	if ch.ReadOnly {
		a.page = home
		a.openThread(ch)
	} else {
		a.jumpChat(ch.ID)
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func notificationChat(v inbox.Overview, peer, id string) (inbox.Chat, bool) {
	for _, ch := range v.Chats {
		if alertID(peer, ch.ID) == id {
			return ch, true
		}
	}
	// A new conversation may have replaced the original since the alert.
	// Only directory history can be opened directly in read-only mode.
	for _, ch := range v.Archived {
		if ch.ReadOnly && ch.PermissionScope == inbox.PermissionDirectory && alertID(peer, ch.ID) == id {
			return ch, true
		}
	}
	return inbox.Chat{}, false
}

func alertSignature(v inbox.Overview) string {
	var b strings.Builder
	for _, ch := range v.Chats {
		if !ch.Unread && !ch.Pending {
			continue
		}
		b.WriteString(ch.ID)
		b.WriteByte(':')
		b.WriteString(strconv.FormatInt(ch.ReadRevision(), 10))
		b.WriteByte('/')
		b.WriteString(strconv.FormatBool(ch.Pending))
		b.WriteByte('/')
		b.WriteString(strconv.FormatBool(ch.Running))
		b.WriteByte('/')
		b.WriteString(ch.Waiting)
		b.WriteByte('\n')
	}
	return b.String()
}

func (a *app) onNotices(v inbox.Overview) {
	n := &a.alerts
	if a.demo != nil || a.controller == nil || !v.Connected {
		return
	}
	if n.askOnConnect && !a.inactive && !n.enabled {
		a.toggleNotifications()
		return
	}
	if !n.enabled {
		return
	}
	a.routeNotification()
	signature := alertSignature(v)
	if n.reading {
		n.dirty = signature != n.last
		return
	}
	if n.seen != nil && signature == n.last {
		return
	}
	n.reading, n.dirty, n.last = true, false, signature
	ctrl := a.controller
	if n.ctx == nil {
		n.ctx, n.cancel = context.WithCancel(a.host)
	}
	ctx := n.ctx
	go func() {
		read, stop := context.WithTimeout(ctx, 5*time.Second)
		notices, err := ctrl.Notifications(read)
		stop()
		a.post(ctx, func() {
			n.reading = false
			if err == nil {
				for _, msg := range n.fresh(notices, a.overview, a.address) {
					a.showNotice(ctx, msg)
				}
			} else {
				n.last = "retry"
			}
			if n.dirty {
				a.onNotices(a.overview)
			}
		})
	}()
}

type sessionAlert struct{ session, message string }

func (n *notificationState) fresh(notices []wire.Object, overview inbox.Overview, address wire.Object) []sessionAlert {
	chats := make(map[string]bool, len(overview.Chats))
	for _, ch := range overview.Chats {
		chats[ch.ID] = ch.Unread || ch.Pending
	}
	current := map[string]bool{}
	var alerts []sessionAlert
	seenChat := map[string]bool{}
	for _, notice := range notices {
		id := sdk.ObjectAt(notice, "id")
		if id == nil || id["cursor"] == nil || wire.String(id, "entry") != wire.EntryID(address) || wire.String(id, "node") != wire.String(address, "id") {
			continue
		}
		key := wire.Encode(id)
		current[key] = true
		if n.seen == nil || n.seen[key] || notice["read"] == true {
			continue
		}
		session := wire.String(notice, "session")
		if session == "" {
			session = wire.String(sdk.ObjectAt(id, "target"), "Session")
		}
		if session == "" || !chats[session] || seenChat[session] {
			continue
		}
		var message string
		switch wire.String(notice, "kind") {
		case "Completed":
			message = i18n.T("notifications_task_completed")
		case "Failed":
			message = i18n.T("notifications_task_failed")
		case "Approval":
			message = i18n.T("notifications_approval_needed")
		case "Input":
			message = i18n.T("notifications_your_reply_is_needed")
		default:
			// Diagnostics such as compaction errors replace the ordinary
			// Failed notice. Never forward raw diagnostics to the lock screen.
			if wire.String(sdk.ObjectAt(notice, "kind"), "Notification") != "error" {
				continue
			}
			message = i18n.T("notifications_session_error")
		}
		seenChat[session] = true
		alerts = append(alerts, sessionAlert{session, message})
	}
	n.seen = current
	return alerts[:min(len(alerts), 4)]
}

func (a *app) showNotice(ctx context.Context, msg sessionAlert) {
	if !a.inactive {
		if !a.transcriptVisible() || a.thread.chat.ID != msg.session {
			a.alerts.toast = msg.message
		}
		return
	}
	id := alertID(wire.RouteKey(a.address), msg.session)
	go func() {
		delivery, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		err := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: "Sailry", Body: msg.message}).ShowContext(delivery)
		if err != nil && ctx.Err() == nil {
			a.post(ctx, func() { a.alerts.toast = i18n.T("notifications_check_permissions") })
		}
	}()
}
