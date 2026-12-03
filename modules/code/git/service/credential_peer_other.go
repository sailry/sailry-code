//go:build !darwin && !linux && !windows

package git

func localCredentialPeer(uintptr) int { return 0 }
func credentialParent(int) int        { return 0 }
