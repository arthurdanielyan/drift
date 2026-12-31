//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// procTable is every process's parent, from a Toolhelp snapshot.
func procTable() map[int]procInfo {
	table := map[int]procInfo{}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return table
	}
	defer syscall.CloseHandle(snap)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		table[int(e.ProcessID)] = procInfo{ppid: int(e.ParentProcessID)}
	}
	return table
}

// procPPID is only used on Linux.
func procPPID(int) (int, bool) { return 0, false }

// detachAttr starts the server without a console and outside the Claude session's process group.
func detachAttr() *syscall.SysProcAttr {
	const detachedProcess = 0x00000008
	return &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}
