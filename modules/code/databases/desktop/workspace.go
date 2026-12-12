package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type resultOrigin struct {
	profile  protocol.DatabaseProfile
	database *string
	sql      string
	table    *protocol.DatabaseTable
	keys     []string
}

type logSummary struct {
	fault     *protocol.Fault
	count     int
	hasResult bool
}

type queryLogEntry struct {
	id          string
	sql         string
	database    *string
	timestampMs int64
	elapsedSec  float64
	hasElapsed  bool
	summary     *logSummary
	pending     *pendingOp
}

type pendingOp struct {
	id          protocol.RequestID
	commandKind string
	running     bool
	unknown     bool
	done        bool
	output      protocol.Output
	fault       *protocol.Fault
	uncertainty *protocol.Fault
	origin      *resultOrigin
	present     bool
	after       func(protocol.Output)
	onError     func()
}

type confirmAction struct {
	title       string
	actionLabel string
	message     string
	targets     []removeTarget
	origin      *resultOrigin
	run         func()
}

type removeTarget struct {
	name, detail string
}

type dbWorkspace struct {
	parentCtx context.Context
	ctx       context.Context
	cancel    context.CancelFunc
	visible   func() bool
	services  view.Services
	reqs      *requestManager
	entries   *view.Visibility
	sidebar   *dbSidebar
	assistant *assistantView

	connected bool
	profiles  []protocol.DatabaseProfile
	ssh       []sshChoice
	projects  []protocol.Project

	opened  protocol.DatabaseID
	home    bool
	catalog *dbCatalog
	result  *protocol.DatabaseResultSet
	origin  *resultOrigin
	epoch   uint64
	page    int

	logs        []*queryLogEntry
	selectedLog string
	historyPage int
	histories   map[protocol.DatabaseID]view.ConversationToolHistory

	catalogOpen  bool
	catalogWidth float32
	historyOpen  bool
	resultsRatio float32

	sqlOpen      bool
	sqlDraft     string
	editorOpen   bool
	editor       *editorDraft
	confirmOpen  bool
	confirmation *confirmAction
	pending      *pendingOp
	toastSeq     uint64

	resultsTable *dbTableState
	historyTable *dbTableState

	hasEntry        bool
	lastEntry       string
	refreshing      bool
	refreshAgain    bool
	refreshProjects bool
	refreshCatalog  bool
}

func newWorkspace(parent context.Context, visible func() bool, services view.Services) *dbWorkspace {
	ctx, cancel := context.WithCancel(parent)
	w := &dbWorkspace{
		parentCtx:       parent,
		ctx:             ctx,
		cancel:          cancel,
		visible:         visible,
		services:        services,
		reqs:            newRequestManager(services),
		entries:         view.NewVisibility(),
		connected:       true,
		histories:       map[protocol.DatabaseID]view.ConversationToolHistory{},
		catalogOpen:     true,
		catalogWidth:    220,
		historyOpen:     false,
		resultsRatio:    68,
		resultsTable:    newDBTableState(),
		historyTable:    newDBTableState(),
		refreshProjects: true,
	}
	w.sidebar = newDBSidebar(w)
	w.assistant = newAssistantView(services, w.onAssistantTools)
	return w
}

func (w *dbWorkspace) start() {
	if w.services.Next == nil {
		return
	}
	go w.watchChanges()
}

func (w *dbWorkspace) watchChanges() {
	seen := ""
	for w.ctx.Err() == nil {
		change, err := w.entries.NextChange(w.ctx, w.services, seen)
		if err != nil {
			if w.ctx.Err() != nil {
				return
			}
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-w.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		seen = change.Cursor
		ev := change
		w.post(func(c *ui.Context) {
			w.applyChange(ev)
		})
	}
}

func (w *dbWorkspace) applyChange(change view.ChangeEvent) {
	entered := w.hasEntry && w.lastEntry != change.Entry
	w.hasEntry = true
	w.lastEntry = change.Entry
	reconnected := !w.connected && change.Connected
	w.connected = change.Connected
	if entered || reconnected {
		w.refreshProjects = true
		w.refreshCatalog = true
	}
	if change.Connected {
		w.refresh(false, false)
	}
}

func (w *dbWorkspace) post(fn func(*ui.Context)) {
	if w.ctx.Err() != nil || w.services.Post == nil {
		return
	}
	w.services.Post(func(c *ui.Context) {
		if w.ctx.Err() == nil {
			fn(c)
		}
	})
}

func (w *dbWorkspace) sync() {
	shown := w.visible != nil && w.visible()
	w.entries.Set(w.ctx, shown)
	if !shown && w.assistant != nil {
		w.assistant.releaseCurrent()
	}
}

func (w *dbWorkspace) close() {
	w.entries.Set(w.ctx, false)
	if w.assistant != nil {
		w.assistant.close()
	}
	w.cancel()
}

func (w *dbWorkspace) locked() bool {
	return !w.connected || w.pending != nil
}

func (w *dbWorkspace) openedProfile() *protocol.DatabaseProfile {
	if w.opened == (protocol.DatabaseID{}) {
		return nil
	}
	for i := range w.profiles {
		if w.profiles[i].ID == w.opened {
			return &w.profiles[i]
		}
	}
	return nil
}

func (w *dbWorkspace) targetDatabaseName() string {
	if w.catalog != nil && w.catalog.database != nil && *w.catalog.database != "" {
		return *w.catalog.database
	}
	if profile := w.openedProfile(); profile != nil {
		return profile.Name
	}
	return ""
}

func (w *dbWorkspace) validOrigin(origin *resultOrigin) bool {
	if origin == nil || w.opened != origin.profile.ID {
		return false
	}
	current := w.openedProfile()
	return current != nil && profilesEqual(*current, origin.profile)
}

func (w *dbWorkspace) reportFault(f *protocol.Fault) {
	if f == nil {
		f = &protocol.Fault{Code: protocol.ErrorCodeUnavailable}
	}
	w.post(func(c *ui.Context) {
		w.showErrorToast(c, f)
	})
}

func (w *dbWorkspace) showErrorToast(c *ui.Context, f *protocol.Fault) {
	if c == nil {
		return
	}
	label := i18n.T(c, failureKey(f))
	detail := ""
	if f != nil {
		detail = strings.TrimSpace(f.Message)
	}
	msg := label
	if detail != "" && detail != label {
		msg = label + ": " + detail
	}
	w.toastSeq++
	c.AddToast(ui.Toast{
		ID:      fmt.Sprintf("database-error-%d", w.toastSeq),
		Type:    "error",
		Title:   msg,
		Timeout: kit.ToastDuration(c),
	})
}

func (w *dbWorkspace) reportError(err error) {
	if err == nil {
		return
	}
	f := requestFault(err)
	w.reportFault(&f)
}

func (w *dbWorkspace) notice(key string) {
	w.post(func(c *ui.Context) {
		if c == nil {
			return
		}
		c.AddToast(ui.Toast{
			ID:      "database-success",
			Type:    "success",
			Title:   i18n.T(c, key),
			Timeout: kit.ToastDuration(c),
		})
	})
}

func (w *dbWorkspace) writeClipboard(text string) {
	if w.services.WriteClipboard != nil {
		if err := w.services.WriteClipboard(text); err != nil {
			f := requestFault(err)
			w.reportFault(&f)
		}
	}
}

func (w *dbWorkspace) refresh(projects, catalog bool) {
	if projects {
		w.refreshProjects = true
	}
	if catalog {
		w.refreshCatalog = true
	}
	if w.refreshing {
		w.refreshAgain = true
		return
	}
	w.startReload()
}

func (w *dbWorkspace) startReload() {
	w.refreshing = true
	w.refreshAgain = false
	wantProjects := w.refreshProjects
	wantCatalog := w.refreshCatalog
	w.refreshProjects = false
	w.refreshCatalog = false

	go func() {
		var (
			wg       sync.WaitGroup
			profiles []protocol.DatabaseProfile
			sshList  []sshChoice
			projects []protocol.Project
			errDB    error
			errSSH   error
			errProj  error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			profiles, errDB = w.reqs.listDatabases(w.ctx)
		}()
		go func() {
			defer wg.Done()
			sshList, errSSH = w.reqs.listSsh(w.ctx)
		}()
		if wantProjects {
			wg.Add(1)
			go func() {
				defer wg.Done()
				projects, errProj = w.reqs.readProjects(w.ctx)
			}()
		}
		wg.Wait()

		w.post(func(c *ui.Context) {
			w.refreshing = false
			if errDB != nil || errSSH != nil || errProj != nil {
				if wantProjects {
					w.refreshProjects = true
				}
				if wantCatalog {
					w.refreshCatalog = true
				}
				firstErr := errDB
				if firstErr == nil {
					firstErr = errSSH
				}
				if firstErr == nil {
					firstErr = errProj
				}
				if w.ctx.Err() == nil {
					f := requestFault(firstErr)
					w.showErrorToast(c, &f)
				}
			} else {
				w.sidebar.forgetMissingProfiles(profiles)
				w.profiles = profiles
				w.ssh = sshList
				if wantProjects {
					w.projects = projects
				}
				if w.opened != (protocol.DatabaseID{}) && w.openedProfile() == nil {
					w.assistant.releaseIf(w.opened)
					w.clearOpenedState()
				}
				profile := w.openedProfile()
				if wantCatalog && w.catalog != nil && profile != nil && w.pending == nil && !w.catalog.isLoading() {
					w.catalog.profile = *profile
					w.loadCatalog(w.catalog, nil, false)
					for _, name := range w.catalog.expandedNames() {
						dbName := name
						w.loadCatalog(w.catalog, &dbName, false)
					}
				}
			}
			if w.refreshAgain {
				w.startReload()
			}
		})
	}()
}

func (w *dbWorkspace) clearOpenedState() {
	w.opened = protocol.DatabaseID{}
	w.catalog = nil
	w.result = nil
	w.origin = nil
	w.sqlOpen = false
	w.logs = nil
	w.selectedLog = ""
	w.historyPage = 0
	clear(w.histories)
	w.epoch++
	w.page = 0
}

func (w *dbWorkspace) closeOpenedTab() {
	if w.opened == (protocol.DatabaseID{}) || w.openedProfile() == nil || w.pending != nil {
		return
	}
	w.assistant.releaseIf(w.opened)
	w.clearOpenedState()
}

func (w *dbWorkspace) openProfile(profile protocol.DatabaseProfile) {
	if w.locked() {
		return
	}
	w.home = false
	if w.opened != profile.ID {
		if w.opened != (protocol.DatabaseID{}) {
			w.assistant.releaseIf(w.opened)
		}
		clear(w.histories)
		w.opened = profile.ID
		w.sqlOpen = false
		w.logs = nil
		w.selectedLog = ""
		w.historyPage = 0
		w.result = nil
		w.origin = nil
		w.page = 0
		w.epoch++
		w.catalog = newDBCatalog(profile)
	} else if w.catalog != nil {
		w.catalog.profile = profile
	} else {
		w.catalog = newDBCatalog(profile)
	}
	w.loadCatalog(w.catalog, nil, false)
}

func (w *dbWorkspace) loadCatalog(cat *dbCatalog, database *string, reset bool) {
	if cat == nil {
		return
	}
	key := ""
	if database != nil {
		key = *database
	}
	if cat.loading[key] {
		return
	}
	cat.loading[key] = true
	delete(cat.failed, key)
	profileID := cat.profile.ID
	profileRev := cat.profile.Revision

	go func() {
		data, err := w.reqs.browseDatabase(w.ctx, profileID, profileRev, database)
		w.post(func(c *ui.Context) {
			delete(cat.loading, key)
			if err != nil {
				cat.failed[key] = true
				if w.catalog == cat && w.ctx.Err() == nil {
					f := requestFault(err)
					w.showErrorToast(c, &f)
				}
				return
			}
			cat.applyCatalog(data, reset)
		})
	}()
}

func (w *dbWorkspace) executePrepared(id protocol.RequestID, commandKind string, sqlText string, database *string, origin *resultOrigin, present bool, after func(protocol.Output)) {
	if w.pending != nil || !w.connected {
		w.reqs.forget(id)
		return
	}
	op := &pendingOp{
		id:          id,
		commandKind: commandKind,
		running:     true,
		origin:      origin,
		present:     present,
		after:       after,
	}
	w.pending = op
	if commandKind == "query_database" {
		entry := &queryLogEntry{
			id:          id.String(),
			sql:         sqlText,
			database:    database,
			timestampMs: time.Now().UnixMilli(),
			pending:     op,
		}
		w.logs = append(w.logs, entry)
		if len(w.logs) > 100 {
			w.logs = w.logs[len(w.logs)-100:]
		}
	}

	go func() {
		output, flt, err := w.reqs.complete(w.ctx, id)
		w.post(func(c *ui.Context) {
			op.running = false
			if err != nil {
				op.unknown = true
				f := requestFault(err)
				op.uncertainty = &f
			} else if flt != nil {
				if flt.Code == protocol.ErrorCodeOutcomeUnknown {
					op.unknown = true
					op.uncertainty = flt
				} else {
					op.fault = flt
					op.done = true
				}
			} else {
				op.output = output
				op.done = true
			}
			if op.unknown {
				u := op.uncertainty
				if u == nil {
					u = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown}
				}
				w.showErrorToast(c, u)
			}
			w.finishPending(c)
		})
	}()
}

func (w *dbWorkspace) executeCommand(cmd protocol.Command, sqlText string, database *string, origin *resultOrigin, present bool, after func(protocol.Output)) {
	if w.pending != nil || !w.connected {
		return
	}
	id, err := w.reqs.prepareCommand(cmd)
	if err != nil {
		w.reportError(err)
		return
	}
	_, action, _ := codecmd.ActionOf(cmd)
	w.executePrepared(id, action, sqlText, database, origin, present, after)
}

func (w *dbWorkspace) finishPending(c *ui.Context) {
	op := w.pending
	if op == nil || !op.done {
		return
	}
	w.pending = nil
	w.reqs.forget(op.id)

	var queryResult *protocol.DatabaseResultSet
	var outcome protocol.DatabaseOutcome
	hasOutcome := false
	if op.fault == nil {
		outcome, hasOutcome = codecmd.Decode[protocol.DatabaseOutcome](op.output)
		if hasOutcome && outcome.Kind == "query" {
			if rs, ok := protocol.DataAs[protocol.DatabaseResultSet](outcome.Data); ok {
				queryResult = &rs
			}
		}
	}

	idStr := op.id.String()
	for _, entry := range w.logs {
		if entry.id == idStr {
			if !entry.hasElapsed {
				entry.elapsedSec = float64(time.Now().UnixMilli()-entry.timestampMs) / 1000.0
				entry.hasElapsed = true
			}
			entry.summary = summarizeQueryResult(queryResult, op.fault)
			entry.pending = nil
			break
		}
	}

	if op.fault != nil {
		w.showErrorToast(c, op.fault)
		if op.onError != nil {
			op.onError()
		}
		return
	}

	if op.present && queryResult != nil {
		w.result = queryResult
		w.origin = op.origin
		w.epoch++
		w.page = 0
	} else if hasOutcome {
		if outcome.Kind == "connected" {
			if c != nil {
				c.AddToast(ui.Toast{
					ID:      "database-success",
					Type:    "success",
					Title:   i18n.T(c, "db_connected"),
					Timeout: kit.ToastDuration(c),
				})
			}
		}
	}

	if op.after != nil {
		op.after(op.output)
	}
}

func (w *dbWorkspace) checkPending() {
	op := w.pending
	if op == nil || op.running || !op.unknown {
		return
	}
	op.running = true
	go func() {
		kind, output, flt, err := w.reqs.outcome(w.ctx, op.id)
		w.post(func(c *ui.Context) {
			op.running = false
			if err != nil {
				f := requestFault(err)
				w.showErrorToast(c, &f)
				return
			}
			switch kind {
			case outcomeCompleted:
				if flt != nil {
					if flt.Code == protocol.ErrorCodeOutcomeUnknown {
						op.unknown = true
						op.uncertainty = flt
					} else {
						op.unknown = false
						op.fault = flt
						op.done = true
					}
				} else {
					op.unknown = false
					op.output = output
					op.done = true
				}
			case outcomeNotAdmitted:
				op.unknown = false
				op.fault = &protocol.Fault{Code: protocol.ErrorCodeUnavailable}
				op.done = true
			}
			if op.unknown {
				u := op.uncertainty
				if u == nil {
					u = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown}
				}
				w.showErrorToast(c, u)
			}
			w.finishPending(c)
		})
	}()
}

func (w *dbWorkspace) cancelPending() {
	op := w.pending
	if op == nil {
		return
	}
	if op.commandKind != "query_database" && op.commandKind != "check_database" {
		return
	}
	target := op.id
	unknown := op.unknown
	go func() {
		id, err := w.reqs.prepareCommand(cancelCommand(target))
		if err != nil {
			w.reportError(err)
			return
		}
		defer w.reqs.forget(id)
		_, flt, err := w.reqs.complete(w.ctx, id)
		if err != nil {
			w.reportError(err)
			return
		}
		if flt != nil {
			w.reportFault(flt)
			return
		}
		if unknown {
			w.post(func(*ui.Context) {
				if w.pending == op && op.unknown && !op.running {
					w.checkPending()
				}
			})
		}
	}()
}

func summarizeQueryResult(rs *protocol.DatabaseResultSet, flt *protocol.Fault) *logSummary {
	s := &logSummary{fault: flt, hasResult: rs != nil}
	if rs != nil {
		if len(rs.Columns) > 0 {
			s.count = len(rs.Rows)
		} else {
			s.count = int(rs.AffectedRows)
		}
	}
	return s
}

func (w *dbWorkspace) openSQLDialog(text *string, database *string) {
	if w.locked() {
		return
	}
	if text != nil {
		w.sqlDraft = *text
	}
	if w.catalog != nil {
		w.catalog.database = database
	}
	w.sqlOpen = true
}

func (w *dbWorkspace) runSQL() {
	sqlText := strings.TrimSpace(w.sqlDraft)
	profile := w.openedProfile()
	if sqlText == "" || profile == nil || w.locked() {
		return
	}
	var dbPtr *string
	if w.catalog != nil && w.catalog.database != nil {
		cp := *w.catalog.database
		dbPtr = &cp
	}
	origin := &resultOrigin{
		profile:  cloneProfile(*profile),
		database: dbPtr,
		sql:      sqlText,
	}
	cmd, err := queryCommand(*profile, dbPtr, sqlText, profile.ReadOnly)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executeCommand(cmd, sqlText, dbPtr, origin, true, func(protocol.Output) {
		w.sqlOpen = false
	})
}

func (w *dbWorkspace) makeTableOrigin(dbName string, table protocol.DatabaseTable) *resultOrigin {
	profile := w.openedProfile()
	if profile == nil {
		return nil
	}
	dbCopy := dbName
	tblCopy := table
	engine := profileEngine(*profile)
	return &resultOrigin{
		profile:  cloneProfile(*profile),
		database: &dbCopy,
		table:    &tblCopy,
		sql:      "SELECT * FROM " + sqlTableName(engine, table) + " LIMIT 1000",
	}
}

func (w *dbWorkspace) readTableRows(origin *resultOrigin) {
	if !w.validOrigin(origin) || w.locked() {
		return
	}
	cmd, err := queryCommand(origin.profile, origin.database, origin.sql, true)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executeCommand(cmd, origin.sql, origin.database, origin, true, func(protocol.Output) {
		if !w.validOrigin(origin) || origin.table == nil {
			return
		}
		pkSQL, ok := sqlPrimaryKeys(profileEngine(origin.profile), *origin.table)
		if !ok {
			return
		}
		pkCmd, err := queryCommand(origin.profile, origin.database, pkSQL, true)
		if err != nil {
			return
		}
		w.executeCommand(pkCmd, pkSQL, origin.database, nil, false, func(output protocol.Output) {
			if w.origin != origin {
				return
			}
			outcome, ok := codecmd.Decode[protocol.DatabaseOutcome](output)
			if !ok || outcome.Kind != "query" {
				return
			}
			rs, ok := protocol.DataAs[protocol.DatabaseResultSet](outcome.Data)
			if !ok {
				return
			}
			var keys []string
			for _, row := range rs.Rows {
				if len(row) > 0 && row[0].Kind == "text" {
					if s, ok := protocol.DataAs[string](row[0].Data); ok {
						keys = append(keys, s)
					}
				}
			}
			origin.keys = keys
		})
	})
}

func (w *dbWorkspace) openTableData(dbName string, table protocol.DatabaseTable) {
	origin := w.makeTableOrigin(dbName, table)
	if origin != nil {
		w.readTableRows(origin)
	}
}

func (w *dbWorkspace) openTableStructure(dbName string, table protocol.DatabaseTable) {
	profile := w.openedProfile()
	if profile == nil || w.locked() {
		return
	}
	engine := profileEngine(*profile)
	q, ok := sqlStructure(engine, table)
	if !ok {
		return
	}
	dbCopy := dbName
	origin := &resultOrigin{
		profile:  cloneProfile(*profile),
		database: &dbCopy,
		sql:      q,
	}
	cmd, err := queryCommand(*profile, &dbCopy, q, true)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executeCommand(cmd, q, &dbCopy, origin, true, nil)
}

func (w *dbWorkspace) copyTableDefinition(dbName string, table protocol.DatabaseTable) {
	profile := w.openedProfile()
	if profile == nil || w.locked() {
		return
	}
	engine := profileEngine(*profile)
	q, ok := sqlDefinition(engine, table)
	if !ok {
		return
	}
	dbCopy := dbName
	cmd, err := queryCommand(*profile, &dbCopy, q, true)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executeCommand(cmd, q, &dbCopy, nil, false, func(output protocol.Output) {
		outcome, ok := codecmd.Decode[protocol.DatabaseOutcome](output)
		if !ok || outcome.Kind != "query" {
			return
		}
		rs, ok := protocol.DataAs[protocol.DatabaseResultSet](outcome.Data)
		if !ok {
			return
		}
		if text, ok := sqlDefinitionText(engine, rs); ok {
			w.writeClipboard(text)
		}
	})
}

func (w *dbWorkspace) confirmTableMutation(c *ui.Context, action, dbName string, table protocol.DatabaseTable) {
	profile := w.openedProfile()
	if profile == nil || profile.ReadOnly || w.locked() {
		return
	}
	engine := profileEngine(*profile)
	name := sqlTableName(engine, table)
	origin := w.makeTableOrigin(dbName, table)
	labelKey := "db_table_" + action
	confirmKey := "db_table_" + action + "_confirm"
	title := i18n.T(c, labelKey)
	msg := i18n.T(c, confirmKey, "table", name)
	dbCopy := dbName
	sqlPrefix := "DELETE FROM "
	if action == "drop" {
		sqlPrefix = "DROP TABLE "
	}
	sqlText := sqlPrefix + name
	w.confirmation = &confirmAction{
		title:       title,
		actionLabel: title,
		message:     msg,
		origin:      origin,
		run: func() {
			cmd, err := queryCommand(origin.profile, &dbCopy, sqlText, false)
			if err != nil {
				w.reportError(err)
				return
			}
			w.executeCommand(cmd, sqlText, &dbCopy, nil, true, func(protocol.Output) {
				if action == "clear" {
					w.readTableRows(origin)
				} else if w.catalog != nil {
					w.loadCatalog(w.catalog, &dbCopy, false)
				}
			})
		},
	}
	w.confirmOpen = true
}

func (w *dbWorkspace) collectResultRows(indices []int) [][]protocol.DatabaseValue {
	if w.result == nil {
		return nil
	}
	rows := make([][]protocol.DatabaseValue, 0, len(indices))
	for _, idx := range indices {
		if idx >= 0 && idx < len(w.result.Rows) {
			rows = append(rows, w.result.Rows[idx])
		}
	}
	return rows
}

func (w *dbWorkspace) copyResultRows(indices []int) {
	rows := w.collectResultRows(indices)
	if len(rows) > 0 {
		w.writeClipboard(formatRowsTSV(rows))
	}
}

func (w *dbWorkspace) copyResultSQL(indices []int, kind string) {
	if w.origin == nil || w.origin.table == nil || w.result == nil {
		return
	}
	rows := w.collectResultRows(indices)
	if text, ok := sqlStatements(profileEngine(w.origin.profile), *w.origin.table, w.origin.keys, w.result.Columns, rows, kind); ok {
		w.writeClipboard(text)
	}
}

func (w *dbWorkspace) editResultRowSQL(indices []int) {
	if w.origin == nil || w.origin.table == nil || w.result == nil || len(indices) != 1 || w.locked() {
		return
	}
	rows := w.collectResultRows(indices)
	if text, ok := sqlStatements(profileEngine(w.origin.profile), *w.origin.table, w.origin.keys, w.result.Columns, rows, "update"); ok {
		w.openSQLDialog(&text, w.origin.database)
	}
}

func (w *dbWorkspace) confirmDeleteResultRows(c *ui.Context, indices []int) {
	if w.origin == nil || w.origin.table == nil || w.result == nil || w.locked() || w.origin.profile.ReadOnly {
		return
	}
	rows := w.collectResultRows(indices)
	engine := profileEngine(w.origin.profile)
	text, ok := sqlStatements(engine, *w.origin.table, w.origin.keys, w.result.Columns, rows, "delete")
	if !ok {
		return
	}
	origin := w.origin
	title := i18n.T(c, "db_delete_row")
	msg := i18n.T(c, "db_delete_row_confirm",
		"table", sqlTableName(engine, *origin.table),
		"count", len(rows),
		"sql", text,
	)
	w.confirmation = &confirmAction{
		title:       title,
		actionLabel: title,
		message:     msg,
		origin:      origin,
		run: func() {
			cmd, err := queryCommand(origin.profile, origin.database, text, false)
			if err != nil {
				w.reportError(err)
				return
			}
			w.executeCommand(cmd, text, origin.database, nil, true, func(protocol.Output) {
				w.readTableRows(origin)
			})
		},
	}
	w.confirmOpen = true
}

func (w *dbWorkspace) openEditor(profile *protocol.DatabaseProfile, defaultFolder string) {
	if w.locked() {
		return
	}
	w.closeDialogs()
	w.editor = newEditorDraft(profile, defaultFolder)
	w.editorOpen = true
}

func (w *dbWorkspace) closeDialogs() {
	w.editor = nil
	w.editorOpen = false
	w.confirmation = nil
	w.confirmOpen = false
	w.sqlOpen = false
}

func (w *dbWorkspace) saveEditor(testing bool) {
	ed := w.editor
	if ed == nil || w.locked() {
		return
	}
	profile, err := ed.buildProfile(w.ssh)
	if err != nil {
		w.reportError(err)
		return
	}
	id, err := w.reqs.prepareDatabase(profile, ed.password, testing)
	if err != nil {
		w.reportError(err)
		return
	}
	kind := "save_database"
	if testing {
		kind = "test_database"
	}
	w.executePrepared(id, kind, "", nil, nil, false, func(protocol.Output) {
		w.refresh(false, false)
		if !testing && w.editor == ed {
			w.closeDialogs()
			w.notice("db_saved")
		}
	})
}

func (w *dbWorkspace) checkProfile(profile protocol.DatabaseProfile) {
	if w.locked() {
		return
	}
	cmd, err := checkCommand(profile)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executeCommand(cmd, "", nil, nil, false, nil)
}

func (w *dbWorkspace) moveProfile(profile protocol.DatabaseProfile, folder string) {
	if w.locked() {
		return
	}
	next := cloneProfile(profile)
	next.Folder = strings.TrimSpace(folder)
	id, err := w.reqs.prepareDatabase(next, "", false)
	if err != nil {
		w.reportError(err)
		return
	}
	w.executePrepared(id, "save_database", "", nil, nil, false, func(protocol.Output) {
		w.refresh(false, false)
	})
}

func (w *dbWorkspace) renameFolder(oldFolder, nextFolder string) {
	if w.locked() {
		return
	}
	var ids []protocol.DatabaseID
	for _, p := range w.profiles {
		if strings.TrimSpace(p.Folder) == oldFolder {
			ids = append(ids, p.ID)
		}
	}
	w.moveProfiles(ids, nextFolder)
}

func (w *dbWorkspace) moveProfiles(ids []protocol.DatabaseID, nextFolder string) {
	if w.locked() || len(ids) == 0 {
		return
	}
	nextFolder = strings.TrimSpace(nextFolder)
	var moveNext func(idx int, moved bool)
	moveNext = func(idx int, moved bool) {
		if idx >= len(ids) {
			if moved {
				w.refresh(false, false)
			}
			return
		}
		var target *protocol.DatabaseProfile
		for i := range w.profiles {
			if w.profiles[i].ID == ids[idx] {
				target = &w.profiles[i]
				break
			}
		}
		if target == nil || target.Source != nil || strings.TrimSpace(target.Folder) == nextFolder {
			moveNext(idx+1, moved)
			return
		}
		next := cloneProfile(*target)
		next.Folder = nextFolder
		id, err := w.reqs.prepareDatabase(next, "", false)
		if err != nil {
			if moved {
				w.refresh(false, false)
			}
			w.reportError(err)
			return
		}
		w.executePrepared(id, "save_database", "", nil, nil, false, func(protocol.Output) {
			moveNext(idx+1, true)
		})
		if w.pending == nil {
			if moved {
				w.refresh(false, false)
			}
			return
		}
		if moved {
			w.pending.onError = func() { w.refresh(false, false) }
		}
	}
	moveNext(0, false)
}

func (w *dbWorkspace) confirmRemoveProfile(c *ui.Context, profile protocol.DatabaseProfile) {
	if w.locked() {
		return
	}
	target := cloneProfile(profile)
	title := i18n.T(c, "db_delete")
	w.confirmation = &confirmAction{
		title:       title,
		actionLabel: title,
		message:     i18n.T(c, "db_remove_confirm", "name", target.Name),
		run: func() {
			cmd, err := removeCommand(target)
			if err != nil {
				w.reportError(err)
				return
			}
			w.executeCommand(cmd, "", nil, nil, false, func(protocol.Output) {
				w.refresh(false, false)
			})
		},
	}
	w.confirmOpen = true
}

func removeTargetDetail(profile protocol.DatabaseProfile) string {
	switch profile.Connection.Kind {
	case "sqlite":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](profile.Connection.Data); ok {
			return p.Path
		}
	case "socket":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](profile.Connection.Data); ok {
			return p.Path + " / " + p.Database
		}
	case "network":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](profile.Connection.Data); ok {
			return net.JoinHostPort(p.Host, fmt.Sprint(p.Port)) + " / " + p.Database
		}
	case "ssh":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](profile.Connection.Data); ok {
			return net.JoinHostPort(p.Host, fmt.Sprint(p.Port)) + " / " + p.Database
		}
	}
	return profile.Folder
}

func (w *dbWorkspace) confirmRemoveProfiles(c *ui.Context, profiles []protocol.DatabaseProfile) {
	if len(profiles) == 0 || w.locked() {
		return
	}
	commands := make([]protocol.Command, 0, len(profiles))
	targets := make([]removeTarget, 0, len(profiles))
	ids := make(map[protocol.DatabaseID]struct{}, len(profiles))
	for _, profile := range profiles {
		// Services dispatch profile mutations on the window's local Node; Source marks replicas.
		if profile.Source != nil {
			return
		}
		cmd, err := removeCommand(profile)
		if err != nil {
			w.reportError(err)
			return
		}
		commands = append(commands, cmd)
		targets = append(targets, removeTarget{name: profile.Name, detail: removeTargetDetail(profile)})
		ids[profile.ID] = struct{}{}
	}
	title := i18n.T(c, "db_remove_connections")
	w.confirmation = &confirmAction{
		title:       title,
		actionLabel: title,
		message:     i18n.T(c, "db_remove_connections_confirm", "count", fmt.Sprint(len(targets))),
		targets:     targets,
		run: func() {
			for _, profile := range w.profiles {
				if _, target := ids[profile.ID]; target && profile.Source != nil {
					return
				}
			}
			w.removeProfiles(commands)
		},
	}
	w.confirmOpen = true
}

// Run the confirmed revision-checked removals in order. On error, stop and
// reload so already-completed removals do not stay in the navigation.
func (w *dbWorkspace) removeProfiles(commands []protocol.Command) {
	reload := func() { w.refresh(false, false) }
	if len(commands) == 0 {
		reload()
		return
	}
	w.executeCommand(commands[0], "", nil, nil, false, func(protocol.Output) {
		w.removeProfiles(commands[1:])
	})
	if w.pending == nil {
		reload()
		return
	}
	w.pending.onError = reload
}

func (w *dbWorkspace) executeConfirmation() {
	conf := w.confirmation
	if conf == nil || w.locked() {
		return
	}
	if conf.origin != nil && !w.validOrigin(conf.origin) {
		return
	}
	w.confirmation = nil
	w.confirmOpen = false
	conf.run()
}

func (w *dbWorkspace) historyEntries() []*queryLogEntry {
	out := make([]*queryLogEntry, len(w.logs))
	for i := range w.logs {
		out[len(w.logs)-1-i] = w.logs[i]
	}
	return out
}

func (w *dbWorkspace) historyRevision() string {
	lastID := ""
	if len(w.logs) > 0 {
		lastID = w.logs[len(w.logs)-1].id
	}
	return fmt.Sprintf("%s:%d:%s", w.opened.String(), len(w.logs), lastID)
}

func (w *dbWorkspace) onAssistantTools(id protocol.DatabaseID, snapshot view.ConversationToolHistory) {
	var prevPtr *view.ConversationToolHistory
	if prev, ok := w.histories[id]; ok {
		prevCopy := prev
		prevPtr = &prevCopy
	}
	w.histories[id] = snapshot
	updates := assistantToolUpdates(snapshot, prevPtr)
	profile := w.openedProfile()
	for _, upd := range updates {
		var args struct {
			Connection string  `json:"connection"`
			SQL        string  `json:"sql"`
			Database   *string `json:"database"`
		}
		if json.Unmarshal(upd.call.Arguments, &args) != nil || args.Connection != w.opened.String() {
			continue
		}
		var entry *queryLogEntry
		for _, item := range w.logs {
			if item.id == upd.call.Key {
				entry = item
				break
			}
		}
		if entry == nil {
			entry = &queryLogEntry{
				id:          upd.call.Key,
				sql:         args.SQL,
				database:    args.Database,
				timestampMs: upd.call.TimestampMs,
			}
			w.logs = append(w.logs, entry)
			if len(w.logs) > 100 {
				w.logs = w.logs[len(w.logs)-100:]
			}
		}
		parsed := parseAssistantToolResult(upd.call)
		entry.summary = summarizeQueryResult(parsed.rows, parsed.fault)
		if parsed.rows != nil && profile != nil {
			w.result = parsed.rows
			w.origin = &resultOrigin{
				profile:  cloneProfile(*profile),
				database: entry.database,
				sql:      entry.sql,
			}
			w.epoch++
			w.page = 0
		}
		if parsed.fault != nil && upd.live {
			w.reportFault(parsed.fault)
		}
	}
}

func (w *dbWorkspace) slots() native.WorkspaceSlots {
	current := w.openedProfile()
	var active *protocol.DatabaseProfile
	if !w.home {
		active = current
	}
	slots := native.WorkspaceSlots{
		PreferenceKey:      preferenceKey,
		MinNavigationWidth: 220,
		MinDetailsWidth:    320,
		Navigation:         w.sidebar.render,
		Title: func(c *ui.Context) {
			ui.Text(c, i18n.T(c, "db_title")).FontSize(kit.RowFont).SingleLine()
		},
		Header: func(c *ui.Context) {
			locked := w.locked()
			catLoading := w.catalog != nil && w.catalog.isLoading()
			kit.IconButton(c.Key("db-catalog-toggle"), icons.Table, i18n.T(c, "db_tables_panel"), 28, w.catalogOpen && active != nil).
				Shrink(0).Disabled(active == nil || locked).OnClick(func() {
				if active != nil && !w.locked() {
					w.catalogOpen = !w.catalogOpen
				}
			})
			kit.IconButton(c.Key("db-refresh-catalog"), icons.RotateCw, i18n.T(c, "db_refresh"), 28, false).
				Shrink(0).Disabled(active == nil || catLoading || locked).OnClick(func() {
				if w.catalog != nil && w.openedProfile() != nil && !w.catalog.isLoading() && !w.locked() {
					w.loadCatalog(w.catalog, nil, true)
				}
			})
		},
		Close: func(*ui.Context) {
			w.closeOpenedTab()
		},
	}
	if current != nil {
		slots.Tabs = func(c *ui.Context) {
			selected := ""
			if !w.home {
				selected = current.ID.String()
			}
			kit.NavigationTabs(c, []kit.NavigationTab{{
				ID:            current.ID.String(),
				Label:         current.Name,
				Icon:          icons.HardDrive,
				Closable:      true,
				CloseDisabled: w.pending != nil,
				CloseLabel:    i18n.T(c, "db_close"),
			}}, kit.NavigationTabsProps{
				Selected:   selected,
				CloseLabel: i18n.T(c, "db_close"),
				MaxWidth:   180,
				Select: func(id string) {
					if id == current.ID.String() && w.pending == nil {
						w.home = false
					}
				},
				Close: func(id string) {
					if id == current.ID.String() {
						w.closeOpenedTab()
					}
				},
			})
		}
	}
	if active != nil {
		id := active.ID
		slots.DetailsLabel = "db_assistant"
		slots.Details = func(c *ui.Context) {
			w.assistant.renderBody(c, id)
		}
		slots.DetailsHeader = func(c *ui.Context) {
			w.assistant.renderHeader(c, id, i18n.T(c, "db_assistant"))
		}
	}
	return slots
}

func (w *dbWorkspace) render(c *ui.Context) {
	if w.ctx.Err() != nil {
		return
	}
	profile := w.openedProfile()
	if w.home {
		profile = nil
	}
	dialogOpen := w.editor != nil || w.confirmation != nil || (w.sqlOpen && profile != nil)
	modalRecovery := w.editor != nil || (w.sqlOpen && profile != nil && w.confirmation == nil)
	connecting := !dialogOpen && ((w.pending != nil && !w.pending.unknown && w.pending.commandKind == "check_database") ||
		(profile != nil && w.catalog != nil && w.catalog.isLoading() && len(w.catalog.names) == 0))

	ui.Box(c.Key("db-root")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		ui.Column(c.Key("db-body")).Fill().MinHeight(0).MinWidth(0).Children(func() {
			if w.pending != nil && w.pending.unknown && !modalRecovery {
				w.renderUnknownRecoveryBar(c)
			}
			ui.Box(c.Key("db-content")).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Children(func() {
				if profile == nil {
					// Clean empty landing state (NO saved-connection list!)
					ui.Column(c.Key("db-landing")).Fill().MinHeight(0).MinWidth(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						kit.Result(c, kit.ResultProps{
							Icon:  icons.Database,
							Title: i18n.T(c, "db_workspace_empty"),
							Extra: func() {
								label := i18n.T(c, "db_new")
								kit.Primary(c.Key("db-new"), label, w.locked()).Children(func() {
									ui.Icon(c, icons.Plus).FontSize(15).Shrink(0)
									ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
								}).OnClick(func() {
									w.openEditor(nil, "")
								})
							},
						})
					})
				} else {
					panels := func() {
						if w.historyOpen {
							ui.SplitVerticalPercent(c.Key("db-editor-results"), &w.resultsRatio, func() {
								w.renderResults(c)
							}, func() {
								w.renderHistory(c)
							}).Fill().MinHeight(0).MinWidth(0)
						} else {
							w.renderResults(c)
						}
					}
					ui.Column(c.Key("db-page")).Fill().MinHeight(0).MinWidth(0).Clip().Children(func() {
						if w.catalogOpen {
							ui.Split(c.Key("db-catalog-split"), &w.catalogWidth, func() {
								ui.Box(c.Key("db-catalog-pane")).Fill().MinHeight(0).MinWidth(0).Children(func() {
									w.renderCatalog(c)
								})
							}, panels).Fill().MinHeight(0).MinWidth(0)
						} else {
							panels()
						}
					})
				}
			})
		})

		if connecting {
			ui.Column(c.Key("db-connecting")).Absolute().Top(0).Right(0).Bottom(0).Left(0).
				Background(c.Theme().Background.Alpha(0.55)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.Loader(c, 28)
			})
		}
	})

	// Modal dialogs
	w.renderEditorDialog(c)
	w.renderSQLDialog(c)
	w.renderConfirmDialog(c)
	w.sidebar.renderDialogs(c)
}
