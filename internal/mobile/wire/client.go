// Package wire adapts the Harness mobile bridge to the native Code client.
package wire

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sailry/sailry-harness/sdk/mobile"
)

type Object = mobile.Object

type Client interface {
	Command(context.Context, Object) (Object, error)
	Watch(context.Context, Object, func(Object)) error
}

func String(obj Object, key string) string    { return mobile.String(obj, key) }
func Objects(obj Object, key string) []Object { return mobile.Objects(obj, key) }

func Encode(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(b)
}

// Host revisions can exceed the exact integer range of a float64.
// Reject trailing replies rather than acknowledging a partial response.
func decode(encoded string, out any) error {
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if strings.TrimSpace(encoded[decoder.InputOffset():]) != "" {
		return errors.New("unexpected data after mobile response")
	}
	return nil
}

type runtime interface {
	Call(context.Context, uint64, string, any, any) error
	Close() error
}

type handle struct {
	ID uint64 `json:"handle,string"`
}

type Controller struct {
	bridge runtime
	handle
}

func Open(ctx context.Context, path, version string) (*Controller, error) {
	return open(ctx, Object{"path": path, "software_version": version, "internet": true})
}

func open(ctx context.Context, args Object) (*Controller, error) {
	c := &Controller{bridge: mobile.New()}
	if err := c.bridge.Call(ctx, 0, "open", args, &c.handle); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Controller) Close() error { return c.bridge.Close() }

func (c *Controller) Saved(ctx context.Context) ([]Object, error) {
	var peers []string
	if err := c.bridge.Call(ctx, c.ID, "saved_peers", nil, &peers); err != nil {
		return nil, err
	}
	addresses := make([]Object, len(peers))
	for i, encoded := range peers {
		if err := decode(encoded, &addresses[i]); err != nil {
			return nil, err
		}
	}
	return addresses, nil
}

func (c *Controller) Forget(ctx context.Context, address Object) error {
	return c.bridge.Call(ctx, c.ID, "forget", Object{"address": Encode(address)}, nil)
}

func (c *Controller) NetworkChanged(ctx context.Context) error {
	return c.bridge.Call(ctx, c.ID, "network_changed", nil, nil)
}

func (c *Controller) Notifications(ctx context.Context) ([]Object, error) {
	var encoded string
	if err := c.bridge.Call(ctx, c.ID, "notifications", nil, &encoded); err != nil {
		return nil, err
	}
	var view Object
	if err := decode(encoded, &view); err != nil {
		return nil, err
	}
	return Objects(view, "notices"), nil
}

func (c *Controller) Connect(ctx context.Context, address Object) (*Connection, error) {
	conn := &Connection{bridge: c.bridge}
	if err := c.bridge.Call(ctx, c.ID, "connect", Object{"address": Encode(address)}, &conn.handle); err != nil {
		return nil, err
	}
	return conn, nil
}

type Connection struct {
	bridge runtime
	handle
	media *mediaCache
}

func (c *Connection) Close() error {
	return c.bridge.Call(context.Background(), c.ID, "close", nil, nil)
}

// SeedSnapshot lets the existing host protocol request only changes since
// the stored cursor. The bridge validates the node before applying a seed.
func (c *Connection) SeedSnapshot(ctx context.Context, snapshot Object) error {
	return c.bridge.Call(ctx, c.ID, "seed_snapshot", Object{"snapshot": snapshot}, nil)
}

// Watch delivers ordered host, conversation or topic views until cancellation.
// Backpressure is intentional for stateful streams such as the terminal.
func (c *Connection) Watch(ctx context.Context, args Object, receive func(Object)) error {
	watch, err := c.Observe(ctx, args)
	if err != nil {
		return err
	}
	defer watch.Close()
	for ctx.Err() == nil {
		view, err := watch.Next(ctx)
		if err != nil {
			return err
		}
		if ctx.Err() == nil {
			receive(view)
		}
	}
	return ctx.Err()
}

// RecentView borrows the existing connection for just the first live page.
// Unlike an open conversation it never requests older pages or tool details.
func (c *Connection) RecentView(ctx context.Context, id string) (Object, error) {
	w, err := c.Observe(ctx, Object{"session": id, "recent": true})
	if err != nil {
		return nil, err
	}
	defer w.Close()
	for ctx.Err() == nil {
		view, err := w.Next(ctx)
		if err != nil || view["removed"] == true || view["error"] != nil || view["connected"] == true && view["snapshot"] != nil {
			return view, err
		}
	}
	return nil, ctx.Err()
}

// Observation owns one observer. Its reader and controls share one history
// cursor and one set of retained tool details. Close it when its page exits.
type Observation struct {
	bridge runtime
	handle
}

func (c *Connection) Observe(ctx context.Context, args Object) (*Observation, error) {
	method := "watch"
	if _, ok := args["topic"]; ok {
		method = "watch_topic"
	} else if _, ok := args["session"]; ok {
		method = "watch_conversation"
	} else if _, ok := args["query"]; ok {
		method = "watch_usage"
	}
	watch := &Observation{bridge: c.bridge}
	if err := c.bridge.Call(ctx, c.ID, method, args, &watch.handle); err != nil {
		return nil, err
	}
	return watch, nil
}

func (w *Observation) Next(ctx context.Context) (Object, error) {
	var view Object
	err := w.bridge.Call(ctx, w.ID, "next", Object{"raw_view": true}, &view)
	return view, err
}

func (w *Observation) LoadOlder(ctx context.Context) error {
	return w.bridge.Call(ctx, w.ID, "load_older", nil, nil)
}

func (w *Observation) Track(ctx context.Context, items []Object) error {
	return w.bridge.Call(ctx, w.ID, "track_tools", Object{"selection": Encode(Object{"items": items})}, nil)
}

func (w *Observation) Close() error {
	return w.bridge.Call(context.Background(), w.ID, "close", nil, nil)
}

// CommandError retains the prepared request for a status lookup. It may
// contain private input and must never be logged.
type CommandError struct {
	Fault    mobile.Fault
	Request  string
	Released bool
}

func (e *CommandError) Error() string { return e.Fault.Error() }

func (c *Connection) Command(ctx context.Context, command Object) (Object, error) {
	prepared, err := c.Prepare(ctx, command)
	if err != nil {
		return nil, err
	}
	return c.Execute(ctx, prepared)
}

// Prepare assigns an identity locally. A durable sender can commit this
// identity before handing the request to the transport.
func (c *Connection) Prepare(ctx context.Context, command Object) (string, error) {
	body, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	var prepared string
	if err := c.bridge.Call(ctx, c.ID, "prepare", Object{"command": string(body)}, &prepared); err != nil {
		return "", err
	}
	if prepared == "" {
		return "", errors.New("missing prepared command")
	}
	return prepared, nil
}

func (c *Connection) Execute(ctx context.Context, prepared string) (Object, error) {
	return c.outcome(ctx, "execute", prepared)
}

// Resolve asks the host for an uncertain outcome without replaying the input.
func (c *Connection) Resolve(ctx context.Context, prepared string) (Object, error) {
	return c.outcome(ctx, "resolve", prepared)
}

func (c *Connection) outcome(ctx context.Context, method, prepared string) (Object, error) {
	// After execution starts a lost or malformed reply cannot establish
	// whether a mutation happened. Retain the original id for resolution.
	unknown := &CommandError{Fault: mobile.Fault{Code: "outcome_unknown", Message: "Command outcome is unknown"}, Request: prepared}
	var response string
	if err := c.bridge.Call(ctx, c.ID, method, Object{"request": prepared}, &response); err != nil {
		return nil, unknown
	}
	var result struct {
		OK       Object
		Err      *mobile.Fault
		Released bool
	}
	if err := decode(response, &result); err != nil || result.Err != nil && result.OK != nil {
		return nil, unknown
	}
	if result.Err != nil {
		return nil, &CommandError{*result.Err, prepared, result.Released}
	}
	if result.OK == nil {
		return nil, unknown
	}
	return result.OK, nil
}
