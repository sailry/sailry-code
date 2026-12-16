package wire

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/sailry/sailry-harness/sdk/mobile"
)

func directoryPeer(entry, target string) Object {
	return Object{
		"id": target, "entry_address": Object{"id": entry},
		"route":        Object{"entry": entry, "target": target},
		"relationship": Object{"direct": entry == target},
	}
}

type peerScript []string

func (s peerScript) Close() error { return nil }
func (s peerScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	if id != 17 || method != "peers" || args != nil {
		return errors.New("unexpected operation")
	}
	*dest.(*[]string) = s
	return ctx.Err()
}

func TestPeersDirectory(t *testing.T) {
	child := directoryPeer("a", "b")
	child["resource_source"] = Object{"revision": json.Number("9007199254740993")}
	controller := &Controller{bridge: peerScript{Encode(child)}, handle: handle{ID: 17}}
	peers, err := controller.Peers(t.Context())
	if err != nil || len(peers) != 1 || Encode(peers[0]) != Encode(child) {
		t.Fatalf("directory = %v, %v", peers, err)
	}
	controller.bridge = peerScript{}
	if peers, err := controller.Peers(t.Context()); err != nil || peers == nil || len(peers) != 0 {
		t.Fatalf("empty directory = %v, %v", peers, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if peers, err := controller.Peers(ctx); !errors.Is(err, context.Canceled) || peers != nil {
		t.Fatalf("canceled directory = %v, %v", peers, err)
	}
	for _, invalid := range []string{
		"{", "null", `{"id":"a/b"}`, `{"id":"b","relationship":{"direct":false}}`,
		`{"id":"b","route":{"entry":"a"}}`,
		`{"id":"b","entry_address":{"id":"c"},"route":{"entry":"a"}}`,
		`{"id":"b","entry_address":{"id":"a"},"route":{"entry":"a","target":"c"}}`,
	} {
		controller.bridge = peerScript{Encode(child), invalid}
		if peers, err := controller.Peers(t.Context()); err == nil || peers != nil {
			t.Errorf("accepted partial directory %s", invalid)
		}
	}
}

func TestDirectoryRouteIdentity(t *testing.T) {
	a, b := Object{"id": "a"}, directoryPeer("b", "b")
	ab, cb := directoryPeer("a", "b"), directoryPeer("c", "b")
	if !Direct(a) || !Direct(b) || Direct(ab) || Direct(nil) || EntryID(ab) != "a" || RouteKey(nil) != "" {
		t.Fatal("unexpected entry identity")
	}
	old := []Object{a, ab, b, cb}
	checkRoutes(t, MergePeers([]Object{a, a, b, {"id": "c"}}, nil, []Object{cb, ab, b, a, ab, {"id": "c"}}), "a", "a/b", "b", "c", "c/b")
	checkRoutes(t, MergePeers([]Object{b}, old, old), "b")
	checkRoutes(t, MergePeers([]Object{b}, old, nil), "b")
	checkRoutes(t, MergePeers(nil, old, old))
	checkRoutes(t, MergePeers([]Object{a, b}, old, []Object{}))
}

func TestDirectoryRefreshFailureAndRecovery(t *testing.T) {
	a, b := directoryPeer("a", "a"), directoryPeer("b", "b")
	ab, ba := directoryPeer("a", "b"), directoryPeer("b", "a")
	saved, old := []Object{a, b}, []Object{a, ab, b, ba}
	offline := MergePeers(saved, old, nil)
	checkRoutes(t, offline, "a", "a/b", "b", "b/a")
	if !Unavailable(offline[1]) || !Unavailable(offline[3]) || Unavailable(ab) || Unavailable(a) {
		t.Fatal("offline children must not mutate cached views or block direct peers")
	}
	a["resource_routes_incomplete"] = true
	partial := MergePeers(saved, old, saved)
	checkRoutes(t, partial, "a", "a/b", "b")
	if !Unavailable(partial[1]) {
		t.Fatal("stale child reported available")
	}
	denied := directoryPeer("a", "b")
	denied["source_fault"] = Object{"code": "permission_denied"}
	listed := MergePeers(saved, partial, []Object{a, denied, b})
	checkRoutes(t, listed, "a", "a/b", "b")
	if String(mobile.ObjectAt(listed[1], "source_fault"), "code") != "permission_denied" {
		t.Fatal("directory fault was lost")
	}
	delete(a, "resource_routes_incomplete")
	fresh := MergePeers(saved, listed, old)
	checkRoutes(t, fresh, "a", "a/b", "b", "b/a")
	if Unavailable(fresh[1]) {
		t.Fatal("fresh directory retained offline status")
	}
	checkRoutes(t, MergePeers(saved, fresh, saved), "a", "b")
}

func checkRoutes(t *testing.T, peers []Object, want ...string) {
	t.Helper()
	got := make([]string, len(peers))
	for i, peer := range peers {
		got[i] = RouteKey(peer)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes %q, want %q", got, want)
	}
}

func TestLocalOnlyUsesPairedComputer(t *testing.T) {
	local := Object{"Libp2p": "/ip4/192.168.1.10/tcp/1234"}
	relay := Object{"Libp2p": "/dns4/relay.example/tcp/4001/p2p/id/p2p-circuit"}
	child := directoryPeer("a", "b")
	child["addrs"] = []Object{relay}
	entry := child["entry_address"].(Object)
	entry["addrs"] = []Object{local, {"Libp2p": "/ip6/fd00::1/udp/2345/quic-v1"}}
	if !LocalOnly(child) || !LocalOnly(entry) {
		t.Fatal("missing local route hint")
	}
	for _, extra := range []Object{relay, {"Libp2p": "/ip4/192.168.1.10/tcp/1234/p2p/id/p2p-circuit"}, {"Libp2p": "/ip4/203.0.113.1/tcp/2345"}, {"Future": "opaque"}} {
		entry["addrs"] = []Object{local, extra}
		if LocalOnly(child) {
			t.Fatal("misidentified potential remote route")
		}
	}
	if LocalOnly(nil) {
		t.Fatal("missing metadata is not local-only")
	}
}
