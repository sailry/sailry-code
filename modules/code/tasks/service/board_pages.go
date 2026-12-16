package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type BoardCursor struct {
	Snapshot string `json:"snapshot,omitempty"`
	Offset   int    `json:"offset,omitempty"`
}

type boardPage struct {
	BoardCursor
	Total int    `json:"total"`
	Chunk []byte `json:"chunk"`
}

// Base64 leaves room for the cursor inside the native module's JSON limit.
const boardChunkBytes = (protocol.NativeModuleJSONLimit - 1024) / 4 * 3

func boardDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BoardFileVersion identifies the atomic file replacement or database write
// generation behind a projection.
type BoardFileVersion struct {
	info  fs.FileInfo
	dbSeq uint64
	useDB bool
}

func (s *Store) BoardFileVersion() BoardFileVersion {
	if db := s.activeDB(); db != nil {
		return BoardFileVersion{dbSeq: db.WriteSequence(), useDB: true}
	}
	info, _ := os.Stat(s.path)
	return BoardFileVersion{info: info}
}

func (v BoardFileVersion) Matches(other BoardFileVersion) bool {
	if v.useDB || other.useDB {
		return v.useDB && other.useDB && v.dbSeq != 0 && v.dbSeq == other.dbSeq
	}
	return v.info != nil && other.info != nil && os.SameFile(v.info, other.info) &&
		v.info.Size() == other.info.Size() && v.info.ModTime().Equal(other.info.ModTime())
}

type BoardDocument struct {
	data     json.RawMessage
	snapshot string
}

func NewBoardDocument(data json.RawMessage) BoardDocument {
	return BoardDocument{data: data, snapshot: boardDigest(data)}
}

// EncodeBoardPage operates on the caller's already authorized projection.
// Concurrent writes or permission changes invalidate the old cursor.
func EncodeBoardPage(document json.RawMessage, cursor BoardCursor) (json.RawMessage, error) {
	return NewBoardDocument(document).Page(cursor)
}

func (d BoardDocument) Page(cursor BoardCursor) (json.RawMessage, error) {
	document := d.data
	if cursor.Offset < 0 || cursor.Offset%boardChunkBytes != 0 || (cursor.Offset == 0) != (cursor.Snapshot == "") {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid board cursor"}
	}
	if cursor.Offset == 0 && len(document) <= protocol.NativeModuleJSONLimit && (protocol.NativeModuleResult{Output: document}).Validate() == nil {
		return document, nil
	}
	if cursor.Offset != 0 && (cursor.Snapshot != d.snapshot || cursor.Offset >= len(document)) {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "board changed while reading"}
	}
	end := cursor.Offset + min(len(document)-cursor.Offset, boardChunkBytes)
	cursor.Snapshot = d.snapshot
	return json.Marshal(boardPage{BoardCursor: cursor, Total: len(document), Chunk: document[cursor.Offset:end]})
}

func ReadBoardDocument(ctx context.Context, fetch func(BoardCursor) (json.RawMessage, error)) (json.RawMessage, error) {
	var cursor BoardCursor
	var data []byte
	var total, restarts int
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := fetch(cursor)
		if err != nil {
			var fault *protocol.Fault
			if cursor.Offset > 0 && errors.As(err, &fault) && fault.Code == protocol.ErrorCodeRevisionConflict && restarts < 3 {
				restarts++
				cursor, data, total = BoardCursor{}, nil, 0
				continue
			}
			return nil, err
		}
		var page boardPage
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		if cursor.Offset == 0 && page.Snapshot == "" {
			return raw, nil
		}
		if len(page.Snapshot) != 2*sha256.Size || page.Offset != len(data) || page.Total <= page.Offset ||
			len(page.Chunk) != min(boardChunkBytes, page.Total-page.Offset) ||
			(cursor.Offset > 0 && (cursor.Snapshot != page.Snapshot || total != page.Total)) {
			return nil, errors.New("invalid board page")
		}
		data = append(data, page.Chunk...)
		if len(data) == page.Total {
			if boardDigest(data) != page.Snapshot {
				return nil, errors.New("board snapshot digest mismatch")
			}
			return data, nil
		}
		total, cursor = page.Total, BoardCursor{Snapshot: page.Snapshot, Offset: len(data)}
	}
}

// ReadOnlyAction declares which board operations can bypass the mutation ledger.
func ReadOnlyAction(action string) bool {
	switch action {
	case "project_reports", "board_history", "task_report", "command_center_list", "command_center_index", "desk_proposals",
		"report_list", "inbox_list", "inbox_detail", "source_webhook_url", "source_accounts", "source_plugins", "source_contact_list", "triage_detail":
		return true
	default:
		return false
	}
}
