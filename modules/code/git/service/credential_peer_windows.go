package git

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func localCredentialPeer(fd uintptr) int {
	// SIO_AF_UNIX_GETPEERPID on Win10+ AF_UNIX sockets.
	const peerPID = 0x58000100
	var pid, returned uint32
	err := windows.WSAIoctl(windows.Handle(fd), peerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), 4, &returned, nil, 0)
	if err != nil || returned != 4 {
		return 0
	}
	return int(pid)
}

func credentialParent(pid int) int {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(process)
	var info windows.PROCESS_BASIC_INFORMATION
	if err := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return 0
	}
	return int(info.InheritedFromUniqueProcessId)
}
