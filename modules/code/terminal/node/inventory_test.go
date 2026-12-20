package terminalnode

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTerminalInventoryFollowsModuleLifetime(t *testing.T) {
	var stopped error = &protocol.Fault{Code: protocol.ErrorCodeUnavailable}
	unavailable := fmt.Errorf("admission: %w", stopped)
	storage := errors.New("write failed")
	for _, tc := range []struct {
		name           string
		stopping, race bool
		failure, want  error
	}{
		{"final status", false, false, nil, nil},
		{"live failure", false, false, unavailable, unavailable},
		{"already stopped", true, false, unavailable, nil},
		{"shutdown during admission", false, true, unavailable, nil},
		{"storage failure during shutdown", false, true, storage, storage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lifetime, stop := context.WithCancel(t.Context())
			defer stop()
			if tc.stopping {
				stop()
			}
			request, cancel := context.WithCancel(t.Context())
			launch := context.WithoutCancel(request)
			cancel()
			called := false
			info := protocol.TerminalInfo{Status: protocol.TerminalStatus{Kind: "stopped"}}
			err := publishInventory(lifetime, launch, info, func(ctx context.Context, value protocol.TerminalInfo, notify bool) error {
				called = true
				if ctx != launch || ctx.Err() != nil || !notify || value.Status.Kind != "stopped" {
					t.Fatal("lost launch context or final notification")
				}
				if tc.race {
					stop()
				}
				return tc.failure
			})
			if called == tc.stopping || err != tc.want {
				t.Fatalf("called=%v, err=%v, want %v", called, err, tc.want)
			}
		})
	}
}
