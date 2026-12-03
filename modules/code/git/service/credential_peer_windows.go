package git

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func localCredentialPeer(fd uintptr) int {
	// SIO_AF_UNIX_GETPEERPID (_WSAIOR(IOC_VENDOR, 256)) on Win10+ AF_UNIX sockets.
	// Windows afunix.sys populates pid without setting lpcbBytesReturned, so
	// check err == nil && pid != 0 rather than returned == sizeof(pid).
	const peerPID = windows.IOC_OUT | windows.IOC_VENDOR | 256
	var pid, returned uint32
	err := windows.WSAIoctl(windows.Handle(fd), peerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &returned, nil, 0)
	if err != nil || pid == 0 {
		return 0
	}
	return int(pid)
}

func credentialParent(pid int) int {
	if process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
		var info windows.PROCESS_BASIC_INFORMATION
		qerr := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil)
		_ = windows.CloseHandle(process)
		if qerr == nil && info.InheritedFromUniqueProcessId != 0 {
			return int(info.InheritedFromUniqueProcessId)
		}
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if int(entry.ProcessID) == pid {
			return int(entry.ParentProcessID)
		}
	}
	return 0
}
