package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptedCheckpoints(t *testing.T) {
	root := t.TempDir()
	key := bytes.Repeat([]byte{33}, 32)
	const route = "laptop/dev"
	ctx := t.Context()
	open := func(route string, key []byte) *Store {
		t.Helper()
		db, err := Open(root, route, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open(route, key)
	payload := map[string]any{"number": json.Number("9007199254740993"), "private": "readable only here"}
	original := strings.Repeat("markdown paragraph \n", 3200)
	if err := db.Commit(ctx, map[string]any{Overview: payload, "chat/abc": original, Outbox: "sensitive draft"}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := db.Commit(canceled, map[string]any{Overview: "lose this"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled transaction %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(directory(root, route), digest(route)+".sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"chat/abc", "markdown paragraph", "sensitive draft", "readable only here"} {
		if bytes.Contains(body, []byte(s)) {
			t.Fatal("plaintext found")
		}
	}
	var text string
	if found, err := open("laptop/other", key).Read(ctx, Outbox, &text); err != nil || found {
		t.Fatal("crossed route boundary")
	}
	other := open(route, make([]byte, 32))
	if _, err := other.Read(ctx, Outbox, &text); !errors.Is(err, errInvalid) {
		t.Fatal("wrong key opened record")
	}
	other.Close()
	db = open(route, key)
	var obj map[string]any
	if ok, err := db.Read(ctx, Overview, &obj); !ok || err != nil || obj["number"] != payload["number"] {
		t.Fatalf("lost revision %v %v", err, obj)
	}
	if ok, err := db.Read(ctx, "chat/abc", &text); !ok || err != nil || text != original {
		t.Fatalf("invalid compressed record %v", err)
	}
	if _, err := db.db.Exec("UPDATE inbox SET body=(SELECT body FROM inbox WHERE id=?) WHERE id=?", digest(Outbox), digest("chat/abc")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read(ctx, "chat/abc", &text); !errors.Is(err, errInvalid) {
		t.Fatal("ciphertext could be swapped")
	}
	if err := db.Commit(ctx, map[string]any{"chat/abc": nil}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Read(ctx, "chat/abc", &text); err != nil || ok {
		t.Fatal("missed deletion")
	}
	if err := db.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.Read(ctx, Outbox, &text); err != nil || ok {
		t.Fatal("stale outbox after revocation")
	}
	db.Close()
	if err := Forget(root, "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(directory(root, route)); !os.IsNotExist(err) {
		t.Fatal("device directory retained")
	}
}

func BenchmarkSealTimeline(b *testing.B) {
	db, err := Open(b.TempDir(), "laptop/dev", make([]byte, 32))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	body := strings.Repeat("Check the main workspace and compare the latest release notes.\n", 1024)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := db.seal("timeline", body); err != nil {
			b.Fatal(err)
		}
	}
}

func TestConcurrentCompressedPagesRemainIndependent(t *testing.T) {
	db, err := Open(t.TempDir(), "laptop/dev", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []string{"one", "two", "three", "four"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			for i := range 6 {
				value := strings.Repeat(id, 24576+i)
				if err := db.Commit(t.Context(), map[string]any{"chat/" + id: value}); err != nil {
					t.Fatal(err)
				}
				var got string
				if ok, err := db.Read(t.Context(), "chat/"+id, &got); err != nil || !ok || got != value {
					t.Fatalf("page %d: found=%v, error=%v, bytes=%d", i, ok, err, len(got))
				}
			}
		})
	}
}
