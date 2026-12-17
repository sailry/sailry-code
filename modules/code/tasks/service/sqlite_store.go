package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"

	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node/api"
)

const sqliteTasksSchema = `
CREATE TABLE IF NOT EXISTS tasks_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks_items (
	id INTEGER PRIMARY KEY,
	project TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	assignment TEXT NOT NULL DEFAULT '',
	work_id TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL DEFAULT 0,
	payload TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_items_project_status ON tasks_items (project, status);
CREATE INDEX IF NOT EXISTS idx_tasks_items_assignment ON tasks_items (assignment);
CREATE INDEX IF NOT EXISTS idx_tasks_items_work_id ON tasks_items (work_id);
CREATE TABLE IF NOT EXISTS tasks_records (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	item_id INTEGER NOT NULL,
	payload TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_records_item_id ON tasks_records (item_id);
CREATE TABLE IF NOT EXISTS tasks_inbox (
	id INTEGER PRIMARY KEY,
	item_id INTEGER NOT NULL DEFAULT 0,
	state TEXT NOT NULL,
	payload TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_inbox_state_item ON tasks_inbox (state, item_id);
CREATE TABLE IF NOT EXISTS tasks_charters (
	project TEXT PRIMARY KEY,
	payload TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks_sources (
	id TEXT PRIMARY KEY,
	project TEXT NOT NULL,
	payload TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_sources_project ON tasks_sources (project);
CREATE TABLE IF NOT EXISTS tasks_triage (
	id INTEGER PRIMARY KEY,
	project TEXT NOT NULL,
	state TEXT NOT NULL,
	payload TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_triage_project_state ON tasks_triage (project, state);
CREATE TABLE IF NOT EXISTS tasks_blobs (
	section TEXT PRIMARY KEY,
	payload TEXT NOT NULL
);
`

func (s *Store) ensureDBInit(db native.ModuleDB) error {
	entry := s.lockEntry()
	if entry.initDB == db {
		return nil
	}
	ctx := context.Background()
	var migrated bool
	err := db.Write(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, sqliteTasksSchema); err != nil {
			return fmt.Errorf("init tasks schema: %w", err)
		}
		var flag string
		err := conn.QueryRowContext(ctx, `SELECT value FROM tasks_meta WHERE key = 'migrated_from_json'`).Scan(&flag)
		if err == nil && flag == "1" {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if s.path != "" {
			_, statErr := os.Stat(s.path)
			switch {
			case statErr == nil:
				legacy, loadErr := s.loadLegacyJSONLocked()
				if loadErr != nil {
					return fmt.Errorf("read legacy tasks json for migration: %w", loadErr)
				}
				if writeErr := writeStoreDataSQL(ctx, conn, legacy); writeErr != nil {
					return fmt.Errorf("migrate tasks json to sqlite: %w", writeErr)
				}
				migrated = true
			case errors.Is(statErr, os.ErrNotExist):
				// No legacy JSON store exists.
			default:
				return fmt.Errorf("stat legacy tasks json for migration: %w", statErr)
			}
		}
		if _, err := conn.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_meta (key, value) VALUES ('migrated_from_json', '1')`); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	entry.initDB = db
	if migrated && s.path != "" {
		if err := os.Rename(s.path, s.path+".migrated"); err != nil && !errors.Is(err, os.ErrNotExist) {
			sdklogging.Warn("tasks", "rename_migrated_json", sdklogging.ErrorDetail(err))
		}
	}
	return nil
}

// loadLegacyJSONLocked parses assistant-work-items.json using the standard JSON
// loader without mutating the SQLite cache.
func (s *Store) loadLegacyJSONLocked() (storeData, error) {
	legacyStore := &Store{path: s.path, pathErr: s.pathErr}
	return legacyStore.loadJSONDirect()
}

func (s *Store) loadJSONDirect() (storeData, error) {
	if s.pathErr != nil {
		return storeData{}, s.pathErr
	}
	if s.path == "" {
		return storeData{}, errors.New("assistant profile directory is required")
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return storeData{
			Version:     storeVersion,
			Items:       []Item{},
			assignments: make(map[assignmentKey]uint64),
			workIDs:     make(map[nodeWorkKey]uint64),
			retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
		}, nil
	}
	if err != nil {
		return storeData{}, err
	}
	defer file.Close()
	data := storeData{
		assignments: make(map[assignmentKey]uint64),
		workIDs:     make(map[nodeWorkKey]uint64),
		retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return storeData{}, fmt.Errorf("read work item store: %w", err)
	}
	if data.Version < 1 || data.Version > storeVersion {
		return storeData{}, fmt.Errorf("unsupported work item store version %d", data.Version)
	}
	data.Version = storeVersion
	if data.Items == nil {
		data.Items = []Item{}
	}
	if err := data.restoreDeletedItems(); err != nil {
		return storeData{}, err
	}
	data.rebuildIndexes()
	return data, nil
}

func (s *Store) loadReadOnlyDB(db native.ModuleDB) (*storeData, error) {
	if err := s.ensureDBInit(db); err != nil {
		return nil, err
	}
	entry := s.lockEntry()
	seq := db.WriteSequence()
	if entry.hasCache && seq != 0 && entry.dbSeq == seq {
		return &entry.data, nil
	}
	data, err := s.loadFromDB(db)
	if err != nil {
		return nil, err
	}
	entry.data = cloneStoreData(data)
	entry.hasCache = true
	entry.dbSeq = db.WriteSequence()
	entry.metaEnv = nil
	entry.fileInfo = nil
	return &entry.data, nil
}

func (s *Store) loadDB(db native.ModuleDB) (storeData, error) {
	if err := s.ensureDBInit(db); err != nil {
		return storeData{}, err
	}
	entry := s.lockEntry()
	seq := db.WriteSequence()
	if entry.hasCache && seq != 0 && entry.dbSeq == seq {
		return cloneStoreData(entry.data), nil
	}
	data, err := s.loadFromDB(db)
	if err != nil {
		return storeData{}, err
	}
	entry.data = cloneStoreData(data)
	entry.hasCache = true
	entry.dbSeq = db.WriteSequence()
	entry.metaEnv = nil
	entry.fileInfo = nil
	return data, nil
}

func (s *Store) saveDB(db native.ModuleDB, data storeData) error {
	if err := s.ensureDBInit(db); err != nil {
		return err
	}
	entry := s.lockEntry()
	hasPrev := entry.hasCache && entry.dbSeq != 0 && entry.dbSeq == db.WriteSequence()
	prev := entry.data
	prevMetaEnv := entry.metaEnv
	var nextMetaEnv []byte
	ctx := context.Background()
	if err := db.Write(ctx, func(conn *sql.Conn) error {
		if hasPrev {
			var err error
			nextMetaEnv, err = writeStoreDataDiffSQL(ctx, conn, prev, data, prevMetaEnv)
			return err
		}
		var err error
		nextMetaEnv, err = writeStoreDataSQLWithMeta(ctx, conn, data)
		return err
	}); err != nil {
		return err
	}
	cached := cloneStoreData(data)
	cached.rebuildIndexes()
	entry.data = cached
	entry.hasCache = true
	entry.dbSeq = db.WriteSequence()
	entry.metaEnv = nextMetaEnv
	entry.fileInfo = nil
	entry.pendingNotify = true
	if guard := data.guard; guard != nil && entry.taskGuards[guard.item.ID] == guard {
		if item, err := data.item(guard.item.ID); err == nil {
			guard.item = *item
		}
	}
	return nil
}

func (s *Store) loadFromDB(db native.ModuleDB) (storeData, error) {
	ctx := context.Background()
	data := storeData{
		Version:     storeVersion,
		Items:       []Item{},
		assignments: make(map[assignmentKey]uint64),
		workIDs:     make(map[nodeWorkKey]uint64),
		retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
	}
	err := db.Read(ctx, func(conn *sql.Conn) error {
		var envelopeRaw string
		err := conn.QueryRowContext(ctx, `SELECT payload FROM tasks_blobs WHERE section = 'meta_envelope'`).Scan(&envelopeRaw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && envelopeRaw != "" {
			if err := json.Unmarshal([]byte(envelopeRaw), &data); err != nil {
				return fmt.Errorf("decode tasks meta envelope: %w", err)
			}
		}
		data.Version = storeVersion
		data.Items = []Item{}
		data.Records = nil
		data.Inbox = nil
		data.Charters = nil
		data.Sources = nil
		data.TriageItems = nil

		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_items ORDER BY id ASC`, func(raw string) error {
			var it Item
			if err := json.Unmarshal([]byte(raw), &it); err != nil {
				return err
			}
			data.Items = append(data.Items, it)
			return nil
		}); err != nil {
			return err
		}
		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_records ORDER BY seq ASC`, func(raw string) error {
			var rec TaskRecord
			if err := json.Unmarshal([]byte(raw), &rec); err != nil {
				return err
			}
			data.Records = append(data.Records, rec)
			return nil
		}); err != nil {
			return err
		}
		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_inbox ORDER BY id ASC`, func(raw string) error {
			var inb InboxItem
			if err := json.Unmarshal([]byte(raw), &inb); err != nil {
				return err
			}
			data.Inbox = append(data.Inbox, inb)
			return nil
		}); err != nil {
			return err
		}
		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_charters ORDER BY project ASC`, func(raw string) error {
			var ch Charter
			if err := json.Unmarshal([]byte(raw), &ch); err != nil {
				return err
			}
			data.Charters = append(data.Charters, ch)
			return nil
		}); err != nil {
			return err
		}
		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_sources ORDER BY project ASC, id ASC`, func(raw string) error {
			var src ProjectSource
			if err := json.Unmarshal([]byte(raw), &src); err != nil {
				return err
			}
			data.Sources = append(data.Sources, src)
			return nil
		}); err != nil {
			return err
		}
		if err := queryJSONRows(ctx, conn, `SELECT payload FROM tasks_triage ORDER BY id ASC`, func(raw string) error {
			var tr TriageItem
			if err := json.Unmarshal([]byte(raw), &tr); err != nil {
				return err
			}
			data.TriageItems = append(data.TriageItems, tr)
			return nil
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return storeData{}, err
	}
	if err := data.restoreDeletedItems(); err != nil {
		return storeData{}, err
	}
	data.rebuildIndexes()
	return data, nil
}

func queryJSONRows(ctx context.Context, db *sql.Conn, query string, visit func(string) error) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := visit(raw); err != nil {
			return err
		}
	}
	return rows.Err()
}

func writeStoreDataSQL(ctx context.Context, db *sql.Conn, data storeData) error {
	_, err := writeStoreDataSQLWithMeta(ctx, db, data)
	return err
}

func writeStoreDataSQLWithMeta(ctx context.Context, db *sql.Conn, data storeData) ([]byte, error) {
	envelopeRaw, err := marshalStoreMetaEnvelope(data)
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_blobs (section, payload) VALUES ('meta_envelope', ?1)`, string(envelopeRaw)); err != nil {
		return nil, err
	}

	for _, table := range []string{"tasks_items", "tasks_records", "tasks_inbox", "tasks_charters", "tasks_sources", "tasks_triage"} {
		if _, err := db.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return nil, err
		}
	}

	for _, it := range data.Items {
		raw, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO tasks_items (id, project, status, assignment, work_id, updated_at, payload) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
			it.ID, it.Project.String(), string(it.Status), it.Assignment.String(), it.WorkID.String(), it.UpdatedAt, string(raw),
		); err != nil {
			return nil, err
		}
	}
	for _, rec := range data.Records {
		raw, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO tasks_records (item_id, payload) VALUES (?1, ?2)`, rec.ItemID, string(raw)); err != nil {
			return nil, err
		}
	}
	for _, inb := range data.Inbox {
		raw, err := json.Marshal(inb)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO tasks_inbox (id, item_id, state, payload) VALUES (?1, ?2, ?3, ?4)`, inb.ID, inb.Item, string(inb.State), string(raw)); err != nil {
			return nil, err
		}
	}
	for _, ch := range data.Charters {
		raw, err := json.Marshal(ch)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO tasks_charters (project, payload) VALUES (?1, ?2)`, ch.Project.String(), string(raw)); err != nil {
			return nil, err
		}
	}
	for _, src := range data.Sources {
		raw, err := json.Marshal(src)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO tasks_sources (id, project, payload) VALUES (?1, ?2, ?3)`, src.ID, src.Project.String(), string(raw)); err != nil {
			return nil, err
		}
	}
	for _, tr := range data.TriageItems {
		raw, err := json.Marshal(tr)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO tasks_triage (id, project, state, payload) VALUES (?1, ?2, ?3, ?4)`, tr.ID, tr.Project.String(), tr.Status, string(raw)); err != nil {
			return nil, err
		}
	}
	return envelopeRaw, nil
}

func marshalStoreMetaEnvelope(data storeData) ([]byte, error) {
	envelope := data
	envelope.Items = nil
	envelope.Records = nil
	envelope.Inbox = nil
	envelope.Charters = nil
	envelope.Sources = nil
	envelope.TriageItems = nil
	return json.Marshal(envelope)
}

func sameTaskRecordsPrefix(prev, next []TaskRecord) bool {
	if len(next) < len(prev) {
		return false
	}
	for i := range prev {
		if prev[i] != next[i] {
			return false
		}
	}
	return true
}

func writeStoreDataDiffSQL(ctx context.Context, db *sql.Conn, prev, data storeData, prevEnv []byte) ([]byte, error) {
	var err error
	if prevEnv == nil {
		prevEnv, err = marshalStoreMetaEnvelope(prev)
		if err != nil {
			return nil, err
		}
	}
	nextEnv, err := marshalStoreMetaEnvelope(data)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(prevEnv, nextEnv) {
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_blobs (section, payload) VALUES ('meta_envelope', ?1)`, string(nextEnv)); err != nil {
			return nil, err
		}
	}

	// tasks_items: upsert only changed/added items, delete removed IDs.
	prevItems := make(map[uint64]Item, len(prev.Items))
	for _, it := range prev.Items {
		prevItems[it.ID] = it
	}
	nextItemIDs := make(map[uint64]struct{}, len(data.Items))
	for _, it := range data.Items {
		nextItemIDs[it.ID] = struct{}{}
		if old, ok := prevItems[it.ID]; ok && old == it {
			continue
		}
		raw, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT OR REPLACE INTO tasks_items (id, project, status, assignment, work_id, updated_at, payload) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
			it.ID, it.Project.String(), string(it.Status), it.Assignment.String(), it.WorkID.String(), it.UpdatedAt, string(raw),
		); err != nil {
			return nil, err
		}
	}
	for id := range prevItems {
		if _, ok := nextItemIDs[id]; !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM tasks_items WHERE id = ?1`, id); err != nil {
				return nil, err
			}
		}
	}

	// tasks_records: append-only fast path when prefix is unchanged.
	if sameTaskRecordsPrefix(prev.Records, data.Records) {
		for _, rec := range data.Records[len(prev.Records):] {
			raw, err := json.Marshal(rec)
			if err != nil {
				return nil, err
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO tasks_records (item_id, payload) VALUES (?1, ?2)`, rec.ItemID, string(raw)); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := db.ExecContext(ctx, `DELETE FROM tasks_records`); err != nil {
			return nil, err
		}
		for _, rec := range data.Records {
			raw, err := json.Marshal(rec)
			if err != nil {
				return nil, err
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO tasks_records (item_id, payload) VALUES (?1, ?2)`, rec.ItemID, string(raw)); err != nil {
				return nil, err
			}
		}
	}

	// tasks_inbox
	prevInbox := make(map[uint64]InboxItem, len(prev.Inbox))
	for _, inb := range prev.Inbox {
		prevInbox[inb.ID] = inb
	}
	nextInboxIDs := make(map[uint64]struct{}, len(data.Inbox))
	for _, inb := range data.Inbox {
		nextInboxIDs[inb.ID] = struct{}{}
		if old, ok := prevInbox[inb.ID]; ok && reflect.DeepEqual(old, inb) {
			continue
		}
		raw, err := json.Marshal(inb)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_inbox (id, item_id, state, payload) VALUES (?1, ?2, ?3, ?4)`, inb.ID, inb.Item, string(inb.State), string(raw)); err != nil {
			return nil, err
		}
	}
	for id := range prevInbox {
		if _, ok := nextInboxIDs[id]; !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM tasks_inbox WHERE id = ?1`, id); err != nil {
				return nil, err
			}
		}
	}

	// tasks_charters
	prevCharters := make(map[string]Charter, len(prev.Charters))
	for _, ch := range prev.Charters {
		prevCharters[ch.Project.String()] = ch
	}
	nextCharterKeys := make(map[string]struct{}, len(data.Charters))
	for _, ch := range data.Charters {
		key := ch.Project.String()
		nextCharterKeys[key] = struct{}{}
		if old, ok := prevCharters[key]; ok && reflect.DeepEqual(old, ch) {
			continue
		}
		raw, err := json.Marshal(ch)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_charters (project, payload) VALUES (?1, ?2)`, key, string(raw)); err != nil {
			return nil, err
		}
	}
	for key := range prevCharters {
		if _, ok := nextCharterKeys[key]; !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM tasks_charters WHERE project = ?1`, key); err != nil {
				return nil, err
			}
		}
	}

	// tasks_sources
	prevSources := make(map[string]ProjectSource, len(prev.Sources))
	for _, src := range prev.Sources {
		prevSources[src.ID] = src
	}
	nextSourceIDs := make(map[string]struct{}, len(data.Sources))
	for _, src := range data.Sources {
		nextSourceIDs[src.ID] = struct{}{}
		if old, ok := prevSources[src.ID]; ok && reflect.DeepEqual(old, src) {
			continue
		}
		raw, err := json.Marshal(src)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_sources (id, project, payload) VALUES (?1, ?2, ?3)`, src.ID, src.Project.String(), string(raw)); err != nil {
			return nil, err
		}
	}
	for id := range prevSources {
		if _, ok := nextSourceIDs[id]; !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM tasks_sources WHERE id = ?1`, id); err != nil {
				return nil, err
			}
		}
	}

	// tasks_triage
	prevTriage := make(map[uint64]TriageItem, len(prev.TriageItems))
	for _, tr := range prev.TriageItems {
		prevTriage[tr.ID] = tr
	}
	nextTriageIDs := make(map[uint64]struct{}, len(data.TriageItems))
	for _, tr := range data.TriageItems {
		nextTriageIDs[tr.ID] = struct{}{}
		if old, ok := prevTriage[tr.ID]; ok && reflect.DeepEqual(old, tr) {
			continue
		}
		raw, err := json.Marshal(tr)
		if err != nil {
			return nil, err
		}
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO tasks_triage (id, project, state, payload) VALUES (?1, ?2, ?3, ?4)`, tr.ID, tr.Project.String(), tr.Status, string(raw)); err != nil {
			return nil, err
		}
	}
	for id := range prevTriage {
		if _, ok := nextTriageIDs[id]; !ok {
			if _, err := db.ExecContext(ctx, `DELETE FROM tasks_triage WHERE id = ?1`, id); err != nil {
				return nil, err
			}
		}
	}
	return nextEnv, nil
}
