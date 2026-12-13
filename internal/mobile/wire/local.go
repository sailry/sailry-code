//go:build integration

package wire

import "context"

// OpenLocal confines integration test clients to the loopback network.
func OpenLocal(ctx context.Context, path, version string) (*Controller, error) {
	return open(ctx, Object{"path": path, "bind": "127.0.0.1:0", "internet": false, "software_version": version})
}
