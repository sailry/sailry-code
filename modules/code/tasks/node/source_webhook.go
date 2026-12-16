package tasksnode

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Only local forwarders can reach the receiver. A separate profile key keeps
// the URL capability out of board snapshots, plugin bindings and task refs.
type webhookReceiver struct {
	mu     sync.Mutex
	server *http.Server
	key    []byte
	closed bool
}

func (w *webhookReceiver) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.server != nil {
		_ = w.server.Close()
		w.server = nil
	}
}
func (s *BoardService) syncReceiver() error {
	w := &s.webhooks
	w.mu.Lock()
	defer w.mu.Unlock()
	sources, err := s.store.ListProjectSources(protocol.ProjectID{})
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(sources, func(src assistant.ProjectSource) bool { return src.Enabled && src.Kind == assistant.SourceKindWebhook }) {
		if w.server != nil {
			_ = w.server.Close()
			w.server = nil
		}
		return nil
	}
	return s.listenWebhookLocked()
}
func (s *BoardService) listenWebhookLocked() error {
	w := &s.webhooks
	if w.closed || s.profileDir == "" || s.host == nil {
		return errors.New("webhook receiver unavailable")
	}
	if w.server != nil {
		return nil
	}
	path := filepath.Join(s.profileDir, "task-webhook.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		rand.Read(key)
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, err = f.Write(key)
		err = errors.Join(err, f.Close())
	}
	if err != nil || len(key) != 32 {
		return errors.New("webhook receiver key unavailable")
	}
	digest := sha256.Sum256(key)
	addr := fmt.Sprintf("127.0.0.1:%d", 20000+(int(digest[0])*256+int(digest[1]))%29000)
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: addr, Handler: http.HandlerFunc(s.receiveWebhook), ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	// Pausing the last source closes the listener. A forwarder must not reuse
	// a pooled connection from that listener after a quick resume.
	server.SetKeepAlivesEnabled(false)
	w.key = key
	w.server = server
	go func() {
		if err := server.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.server == server {
				w.server = nil
			}
		}
	}()
	return nil
}
func (s *BoardService) webhookURL(src assistant.ProjectSource) string {
	w := &s.webhooks
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server == nil || !src.Enabled || src.Kind != assistant.SourceKindWebhook {
		return ""
	}
	mac := hmac.New(sha256.New, w.key)
	mac.Write([]byte(src.Binding))
	return "http://" + w.server.Addr + "/tasks/" + src.ID + "/" + hex.EncodeToString(mac.Sum(nil))
}
func (s *BoardService) receiveWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Origin") != "" || !strings.HasPrefix(r.URL.Path, "/tasks/") {
		w.WriteHeader(404)
		return
	}
	id, _, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/tasks/"), "/")
	if !ok {
		w.WriteHeader(404)
		return
	}
	src, found, err := s.store.ReadSourceByID(id)
	if err != nil || !found || !hmac.Equal([]byte(s.webhookURL(src)), []byte("http://"+r.Host+r.URL.RequestURI())) {
		w.WriteHeader(404)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if src.Project != (protocol.ProjectID{}) && s.host.CheckProjectAccess(ctx, src.Project, true) != nil {
		w.WriteHeader(403)
		return
	}
	var in struct {
		EventID    string `json:"event_id"`
		ExternalID string `json:"external_id"`
		Title      string `json:"title"`
		Body       string `json:"body"`
		URL        string `json:"url"`
		Revision   string `json:"revision"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	report := assistant.SourceReport{SourceID: src.ID, EventID: in.EventID, ExternalID: in.ExternalID, Title: in.Title, Body: in.Body, URL: safeHTTPURL(in.URL), Revision: in.Revision}
	receipt, fresh, err := s.store.ReceiveSourceReport(s.host.LocalNodeID(), src, report, false, nowOrWall(s.host).UnixMilli())
	if err != nil {
		if errors.Is(err, assistant.ErrRevisionConflict) {
			w.WriteHeader(409)
		} else {
			w.WriteHeader(422)
		}
		return
	}
	if fresh {
		s.routeFeedback(ctx, s.host, src, receipt.Triage)
	}
	if pub, ok := s.host.(native.ProjectTaskWorkPublisher); ok {
		_ = pub.NotifyProjectTaskWorkChanged(ctx)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]uint64{"triage_id": receipt.Triage})
}
