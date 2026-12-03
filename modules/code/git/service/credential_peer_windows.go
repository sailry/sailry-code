package git

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func localCredentialPeer(fd uintptr) int {
	// SIO_AF_UNIX_GETPEERPID (_WSAIOR(IOC_VENDOR, 256)) on Win10+ AF_UNIX sockets.
	// Go sockets use WSA_FLAG_OVERLAPPED bound to the runtime IOCP; setting the
	// low bit on Overlapped.HEvent keeps completion off the poller port.
	const peerPID = windows.IOC_OUT | windows.IOC_VENDOR | 256
	var pid, returned, flags uint32
	if ev, err := windows.CreateEvent(nil, 1, 0, nil); err == nil {
		defer windows.CloseHandle(ev)
		ov := windows.Overlapped{HEvent: ev | 1}
		err = windows.WSAIoctl(windows.Handle(fd), peerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &returned, &ov, 0)
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			err = windows.WSAGetOverlappedResult(windows.Handle(fd), &ov, &returned, true, &flags)
		}
		if err == nil && returned == uint32(unsafe.Sizeof(pid)) {
			return int(pid)
		}
	}
	pid, returned = 0, 0
	err := windows.WSAIoctl(windows.Handle(fd), peerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &returned, nil, 0)
	if err != nil || returned != uint32(unsafe.Sizeof(pid)) {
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
