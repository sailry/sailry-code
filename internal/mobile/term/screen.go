// Package term displays the terminal mirrored by a remote Sailry Code node.
// The remote node owns the PTY, and leaving the page never ends its process.
package term

import (
	"errors"
	"io"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type object = wire.Object

func nested(m object, key string) object {
	value, _ := m[key].(object)
	return value
}

func number(value any) int {
	if n, ok := wire.Integer(value); ok && int64(int(n)) == n {
		return int(n)
	}
	return -1
}

var (
	errGap   = errors.New("terminal frame sequence gap")
	errFrame = errors.New("invalid terminal frame")
)

type size struct{ cols, rows int }

func (s size) viewport() object {
	return object{"columns": s.cols, "rows": s.rows, "pixel_width": s.cols * cellWidth, "pixel_height": s.rows * cellHeight}
}

type screen struct {
	vt *cvt.Emulator
	size
	sequence          int
	applicationCursor bool
}

func (s *screen) close() {
	if s.vt != nil {
		_ = s.vt.Close()
		s.vt = nil
	}
}

func (s *screen) history() int {
	if s.vt == nil || s.vt.IsAltScreen() {
		return 0
	}
	return s.vt.ScrollbackLen()
}

func (s *screen) reset(view size) {
	s.close()
	s.size = view
	s.vt = cvt.NewEmulator(view.cols, view.rows)
	s.vt.SetScrollbackSize(1000)
	s.applicationCursor = false
	s.vt.SetCallbacks(cvt.Callbacks{
		EnableMode: func(m ansi.Mode) {
			if m == ansi.ModeCursorKeys {
				s.applicationCursor = true
			}
		},
		DisableMode: func(m ansi.Mode) {
			if m == ansi.ModeCursorKeys {
				s.applicationCursor = false
			}
		},
	})
	// CVT replies to some queries via an unbuffered pipe. Only the host
	// answers the PTY. Drain locally until Close releases the pipe.
	go io.Copy(io.Discard, s.vt)
}

// A replace envelope carries a VT delta. Only snapshots and viewport
// changes begin a fresh emulator. Every delta must be applied in order.
func (s *screen) apply(item object) error {
	data := nested(item, "data")
	seq := number(data["sequence"])
	if seq < 0 {
		return errFrame
	}
	next := nested(data, "screen")
	snapshot := wire.String(item, "kind") == "terminal_snapshot"
	if !snapshot {
		if wire.String(item, "kind") != "terminal_frame" {
			return errFrame
		}
		if s.vt == nil || seq != s.sequence+1 {
			return errGap
		}
		replace := nested(next, "replace")
		if wire.String(next, "kind") == "replace" {
			replace = nested(next, "data")
		}
		next = nested(replace, "screen")
	}
	vt := nested(next, "vt")
	viewport := nested(vt, "viewport")
	view := size{number(viewport["columns"]), number(viewport["rows"])}
	if view.cols < 1 || view.cols > 500 || view.rows < 1 || view.rows > 200 {
		return errFrame
	}
	values, ok := vt["bytes"].([]any)
	if !ok {
		return errFrame
	}
	dataBytes := make([]byte, len(values))
	for i, entry := range values {
		b := number(entry)
		if b < 0 || b > 255 {
			return errFrame
		}
		dataBytes[i] = byte(b)
	}
	if snapshot || view != s.size {
		s.reset(view)
	}
	s.sequence = seq
	_, err := s.vt.Write(dataBytes)
	return err
}
