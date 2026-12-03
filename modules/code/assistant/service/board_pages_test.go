package assistant

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBoardPagesRestartOnChangedView(t *testing.T) {
	document, err := json.Marshal(map[string]string{"report": strings.Repeat("revision A ", 40000)})
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.ReplaceAll(document, []byte("revision A"), []byte("revision B"))
	calls := 0
	got, err := ReadBoardDocument(t.Context(), func(cursor BoardCursor) (json.RawMessage, error) {
		calls++
		if calls == 1 {
			return EncodeBoardPage(document, cursor)
		}
		return EncodeBoardPage(changed, cursor)
	})
	if err != nil || !bytes.Equal(got, changed) {
		t.Fatalf("mixed board revisions after %d calls: %v", calls, err)
	}
	_, err = ReadBoardDocument(t.Context(), func(cursor BoardCursor) (json.RawMessage, error) {
		raw, err := EncodeBoardPage(changed, cursor)
		if err != nil || cursor.Offset == 0 {
			return raw, err
		}
		var page boardPage
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		page.Chunk[0] ^= 1
		return json.Marshal(page)
	})
	if err == nil {
		t.Fatal("changed report content passed digest validation")
	}
	_, err = EncodeBoardPage(document, BoardCursor{Snapshot: boardDigest(document), Offset: 1})
	if fault, ok := err.(*protocol.Fault); !ok || fault.Code != protocol.ErrorCodeInvalidRequest {
		t.Fatalf("misaligned cursor = %v", err)
	}
}
