//go:build !mygo1

package desktop

import "github.com/sailry/sailry-harness/sdk/desktop/native"

// The released host samples the model and drains watch pulses each frame.
type gitSignals struct{}

func (*repository) changed(gitUpdate)                         {}
func (*repository) diffChanged(string)                        {}
func (*repository) resumeWatch()                              {}
func (p *repository) changeSummary() *native.WorkspaceChanges { return p.summary }
