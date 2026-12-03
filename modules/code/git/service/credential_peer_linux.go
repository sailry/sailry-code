package git

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func localCredentialPeer(fd uintptr) int {
	peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0
	}
	return int(peer.Pid)
}

func credentialParent(pid int) int {
	body, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	// comm can contain whitespace and parentheses. State and parent follow it.
	end := strings.LastIndexByte(string(body), ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(string(body[end+1:]))
	if len(fields) < 2 {
		return 0
	}
	parent, _ := strconv.Atoi(fields[1])
	return parent
}
