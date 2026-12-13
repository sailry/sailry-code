package wire

import (
	"context"
	"errors"
)

// Forward binds an ephemeral loopback port for the lifetime of ctx.
func (c *Connection) Forward(ctx context.Context, remote int) (int, error) {
	if remote < 1 || remote > 65535 {
		return 0, errors.New("invalid remote port")
	}
	var tunnel handle
	if err := c.bridge.Call(ctx, c.ID, "forward_port", Object{"remote_port": remote, "local_port": 0}, &tunnel); err != nil {
		return 0, err
	}
	release := func() { _ = c.bridge.Call(context.Background(), tunnel.ID, "close", nil, nil) }
	var local uint16
	if err := c.bridge.Call(ctx, tunnel.ID, "local_port", nil, &local); err != nil {
		release()
		return 0, err
	}
	if local == 0 {
		release()
		return 0, errors.New("missing local port")
	}
	context.AfterFunc(ctx, release)
	return int(local), nil
}
