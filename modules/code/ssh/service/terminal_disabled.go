//go:build sailry_no_terminal

package service

// A disabled build has no terminal launch hook.
type terminalOpener struct{}
