package databasesnode_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sailry/sailry-code/internal/testsupport/node"
	databasesnode "github.com/sailry/sailry-code/modules/code/databases/node"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	protocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDatabaseConnectionTestTelemetry(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := uint16(listener.Addr().(*net.TCPAddr).Port)
	_ = listener.Close()

	profile := filepath.Join(t.TempDir(), "profile")
	closeLog, err := sdktest.InstallLogging(profile, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeLog)
	sentryServer := nodetest.NewSentry(t)

	node, err := native.StartWithOptions(t.Context(), profile, native.Options{
		Assembly:  native.Assembly{Modules: []native.Module{databasesnode.Module()}},
		Telemetry: sentryServer.Options(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = node.Stop(context.Background()) })

	const rawPassword = "top-secret-db-password-9d"
	secret := protocol.NewSecret(rawPassword)
	draft := protocol.DatabaseProfile{
		ID:       protocol.NewDatabaseID(),
		Name:     "Unreachable Postgres",
		ReadOnly: true,
		Connection: protocol.DatabaseConnection{
			Kind: "network",
			Data: &protocol.DatabaseConnectionNetworkPayload{
				Engine:   protocol.DatabaseEnginePostgres,
				Host:     "127.0.0.1",
				Port:     closedPort,
				Database: "app",
				Username: "admin",
				Tls:      nativeprotocol.DatabaseTlsDisable,
			},
		},
	}
	req := protocol.NewRequest(node.ID(), protocol.Command{
		Kind: "test_database",
		Data: &nativeprotocol.CommandTestDatabasePayload{
			Profile:          draft,
			ExpectedRevision: 0,
			Password:         &secret,
		},
	})
	resp := nodetest.Dispatch(t, node, node.ID(), req)
	if resp.Fault == nil || resp.Fault.Code != protocol.ErrorCodeUnavailable {
		t.Fatalf("test_database returned %+v, want ErrorCodeUnavailable", resp.Fault)
	}
	if !strings.HasPrefix(resp.Fault.Message, "Database connection failed: ") || strings.Contains(resp.Fault.Message, rawPassword) {
		t.Fatalf("unexpected fault message: %q", resp.Fault.Message)
	}

	if err := node.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	logFile, err := sdktest.CurrentLogFile()
	if err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logged), rawPassword) {
		t.Fatal("local log leaked database password")
	}
	if !slices.ContainsFunc(strings.Split(string(logged), "\n"), func(line string) bool {
		return strings.Contains(line, " WARN desktop area=command phase=failed ") &&
			strings.Contains(line, " command=test_database ") &&
			strings.Contains(line, " request="+req.ID.String()+" ") &&
			strings.Contains(line, " code=unavailable")
	}) {
		t.Fatalf("expected WARN log record for test_database failure, got:\n%s", logged)
	}
	if bodies := sentryServer.Bodies(); len(bodies) != 0 {
		t.Fatalf("expected 0 Sentry error events for user-initiated test_database failure, got %d", len(bodies))
	}
}
