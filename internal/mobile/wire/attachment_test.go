package wire

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"lukechampine.com/blake3"
)

type attachmentScript struct {
	script
	receipt   Object
	payload   []byte
	command   string
	opened    bool
	cancelled int
}

func (s *attachmentScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	switch method {
	case "prepare":
		command := String(args.(Object), "command")
		if strings.Contains(command, "cancel_file_transfer") {
			s.cancelled++
		} else {
			s.command = command
		}
		return s.script.Call(ctx, id, method, args, dest)
	case "execute":
		*dest.(*string) = Encode(Object{"Ok": Object{"kind": "attachment_download", "data": s.receipt}})
	case "download_attachment":
		s.opened = true
		dest.(*handle).ID = 42
	case "next":
		*dest.(*[]byte), s.payload = s.payload, nil
	default:
		return s.script.Call(ctx, id, method, args, dest)
	}
	return nil
}

func TestAttachmentThumbnailDoesNotFallBackToOriginal(t *testing.T) {
	body := []byte("host pixels")
	digest := blake3.Sum256(body)
	spec := Object{"size": len(body), "revision": hex.EncodeToString(digest[:]), "worktree": "tree"}
	item := Object{"id": "image", "spec": spec}
	for _, tc := range []struct {
		name    string
		request bool
		thumb   Object
		allow   bool
	}{
		{"missing", true, nil, false},
		{"empty", true, Object{"size": 0, "revision": spec["revision"]}, false},
		{"oversize", true, Object{"size": 2<<20 + 1, "revision": spec["revision"]}, false},
		{"mismatched export", false, spec, false},
		{"thumbnail", true, spec, true},
		{"explicit export", false, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &attachmentScript{receipt: Object{"stream": "s", "attachment": item, "thumbnail": tc.thumb}, payload: body}
			var buf bytes.Buffer
			c := &Connection{bridge: s}
			err := c.Attachment(t.Context(), "chat", item, nil, tc.request, &buf)
			if strings.Contains(s.command, "thumbnail_edge") != tc.request {
				t.Fatal("unexpected thumbnail flag", s.command)
			}
			if tc.allow {
				if err != nil || !s.opened || !s.closed || s.cancelled != 0 || !bytes.Equal(buf.Bytes(), body) {
					t.Fatalf("bad transfer %v %v", err, s)
				}
			} else if !errors.Is(err, errMismatch) || s.opened || s.cancelled != 1 || buf.Len() != 0 {
				t.Fatalf("refused stream must be released without opening it: %v %v", err, s)
			}
		})
	}
}
