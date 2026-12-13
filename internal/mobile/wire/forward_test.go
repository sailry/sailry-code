package wire

import (
	"context"
	"errors"
	"testing"
	"time"
)

type tunnelScript struct {
	closed chan uint64
	fail   bool
}

func (*tunnelScript) Close() error { return nil }
func (s *tunnelScript) Call(ctx context.Context, id uint64, method string, args, dest any) error {
	switch method {
	case "forward_port":
		if args.(Object)["remote_port"] != 3000 || args.(Object)["local_port"] != 0 {
			return errors.New("wrong ports")
		}
		dest.(*handle).ID = 17
	case "local_port":
		if s.fail {
			return errors.New("no port")
		}
		*dest.(*uint16) = 42000
	case "close":
		if ctx.Err() == nil {
			s.closed <- id
		}
	default:
		return errors.New("unexpected request")
	}
	return nil
}
func TestForwardLifetime(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s := &tunnelScript{closed: make(chan uint64, 1), fail: fail}
		ctx, cancel := context.WithCancel(t.Context())
		conn := &Connection{bridge: s}
		local, err := conn.Forward(ctx, 3000)
		cancel()
		if fail != (err != nil) || !fail && local != 42000 {
			t.Fatalf("forward = %d, %v", local, err)
		}
		select {
		case id := <-s.closed:
			if id != 17 {
				t.Fatalf("closed %d", id)
			}
		case <-time.After(time.Second):
			t.Fatal("tunnel was not released")
		}
	}
}
