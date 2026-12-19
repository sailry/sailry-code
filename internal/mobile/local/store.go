// Package local stores the phone's private inbox, outgoing messages and media.
// The caller opens one store for a trusted route, outside the UI thread.
package local

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	Overview      = "overview"
	Outbox        = "outbox"
	maxRecord     = 16 << 20
	historyBudget = 64 << 20
)

var ErrUnavailable = errors.New("mobile storage unavailable")
var errInvalid = errors.New("invalid mobile record")

type Store struct {
	db     *sql.DB
	cipher cipher.AEAD
	scope  string

	// Media files share the pairing directory, not the inbox connection.
	mediaMu  sync.Mutex
	mediaDir string

	// Keep at most one compression workspace for this trusted route.
	// Large streaming updates otherwise allocate a new dictionary per row.
	codecMu sync.Mutex
	encoder *flate.Writer
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// KeyName belongs to the pairing, so forgetting a computer also revokes the
// key protecting every execution target reached through that computer.
func KeyName(route string) string {
	entry, _, _ := strings.Cut(route, "/")
	return "inbox-v1-" + digest(entry)
}

func directory(root, route string) string {
	return filepath.Join(root, "inbox", KeyName(route))
}

func Forget(root, entry string) error {
	if root == "" || entry == "" || strings.Contains(entry, "/") {
		return ErrUnavailable
	}
	return os.RemoveAll(directory(root, entry))
}

func Open(root, route string, key []byte) (*Store, error) {
	if root == "" || route == "" || len(key) != 32 {
		return nil, ErrUnavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	dir := directory(root, route)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	scope := digest(route)
	file := &url.URL{Scheme: "file", Path: filepath.Join(dir, scope+".sqlite3")}
	db, err := sql.Open("sqlite", file.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// The single connection serializes checkpoints with receipt commits.
	// No network callback or main thread owns a write transaction.
	_, err = db.Exec(`
		PRAGMA busy_timeout=750;
		PRAGMA journal_mode=WAL;
		PRAGMA synchronous=FULL;
		PRAGMA wal_autocheckpoint=512;
		PRAGMA journal_size_limit=2097152;
		PRAGMA temp_store=MEMORY;
		CREATE TABLE IF NOT EXISTS inbox(
			id TEXT PRIMARY KEY, saved INTEGER NOT NULL, body BLOB NOT NULL
		) WITHOUT ROWID;`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, cipher: aead, scope: scope, mediaDir: filepath.Join(dir, scope+".media")}, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mediaMu.Lock()
	s.mediaDir = ""
	s.mediaMu.Unlock()
	s.releaseEncoder()
	return s.db.Close()
}

func (s *Store) releaseEncoder() {
	s.codecMu.Lock()
	s.encoder = nil
	s.codecMu.Unlock()
}

func (s *Store) compress(buf *bytes.Buffer, data []byte) error {
	s.codecMu.Lock()
	defer s.codecMu.Unlock()
	if s.encoder == nil {
		w, err := flate.NewWriter(buf, flate.BestSpeed)
		if err != nil {
			return err
		}
		s.encoder = w
	} else {
		s.encoder.Reset(buf)
	}
	// Drop the reference to the compressed record before going idle.
	defer s.encoder.Reset(io.Discard)
	if _, err := s.encoder.Write(data); err != nil {
		return err
	}
	return s.encoder.Close()
}

// Key material and raw identifiers never enter the database, including its
// journal. Bind each ciphertext to both its authenticated route and record.
func (s *Store) seal(id string, value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecord {
		return nil, errInvalid
	}
	var buf bytes.Buffer
	if len(data) >= 4096 {
		buf.WriteByte(1)
		if err := s.compress(&buf, data); err != nil {
			return nil, err
		}
	} else {
		buf.WriteByte(0)
		buf.Write(data)
	}
	return s.cipher.Seal(nil, nil, buf.Bytes(), []byte(s.scope+id)), nil
}

func (s *Store) Read(ctx context.Context, key string, dest any) (bool, error) {
	if s == nil {
		return false, ErrUnavailable
	}
	var body []byte
	id := digest(key)
	err := s.db.QueryRowContext(ctx, "SELECT body FROM inbox WHERE id=? AND length(body)<=?", id, maxRecord+(1<<20)).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	data, err := s.cipher.Open(nil, nil, body, []byte(s.scope+id))
	if err != nil || len(data) == 0 {
		return false, errInvalid
	}
	var r io.Reader = bytes.NewReader(data[1:])
	switch data[0] {
	case 0:
	case 1:
		z := flate.NewReader(r)
		defer z.Close()
		r = z
	default:
		return false, errInvalid
	}
	decoder := json.NewDecoder(io.LimitReader(r, maxRecord+1))
	decoder.UseNumber()
	if decoder.Decode(dest) != nil || decoder.Decode(new(any)) != io.EOF {
		return false, errInvalid
	}
	return true, nil
}

// Commit persists a set of immutable views together. Outbox commits use
// their own transaction and must succeed before transmitting anything.
func (s *Store) Commit(ctx context.Context, values map[string]any) error {
	if s == nil {
		return ErrUnavailable
	}
	encoded := make(map[string][]byte, len(values))
	history := false
	for key, v := range values {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := digest(key)
		if v == nil {
			encoded[id] = nil
			continue
		}
		body, err := s.seal(id, v)
		if err != nil {
			return err
		}
		encoded[id] = body
		history = history || key != Overview && key != Outbox
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, data := range encoded {
		if data == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM inbox WHERE id=?", id)
		} else {
			_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO inbox(id,saved,body) VALUES(?,?,?)", id, time.Now().UnixNano(), data)
		}
		if err != nil {
			return err
		}
	}
	if history {
		_, err = tx.ExecContext(ctx, `DELETE FROM inbox WHERE id IN (
			SELECT id FROM (
				SELECT id, sum(length(body)) OVER (ORDER BY saved DESC, id) AS bytes
				FROM inbox WHERE id NOT IN (?,?)
			) WHERE bytes>?
		)`, digest(Overview), digest(Outbox), historyBudget)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Clear is used when the host explicitly revokes a route. Loss of network
// connectivity alone must never erase messages.
func (s *Store) Clear(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.mediaDir == "" {
		return ErrUnavailable
	}
	s.releaseEncoder()
	_, err := s.db.ExecContext(ctx, "DELETE FROM inbox")
	return errors.Join(err, os.RemoveAll(s.mediaDir))
}
