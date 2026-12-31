//go:build !windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// procTable is every process's parent and tty on macOS, from one ps call; nil elsewhere.
func procTable() map[int]procInfo {
	if runtime.GOOS != "darwin" {
		return nil
	}
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,tty=").Output()
	if err != nil {
		return map[int]procInfo{}
	}
	table := map[int]procInfo{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		info := procInfo{ppid: ppid}
		if len(f) > 2 {
			info.tty = f[2]
		}
		table[pid] = info
	}
	return table
}

// procPPID reads a process's parent from /proc (Linux).
func procPPID(pid int) (int, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	i := bytes.LastIndexByte(b, ')') // the name in (...) may contain spaces
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(f[1])
	return ppid, err == nil
}

// detachAttr starts the server in a session of its own, so it outlives the Claude session.
func detachAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
