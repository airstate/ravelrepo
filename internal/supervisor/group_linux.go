package supervisor

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// groupAlive reports whether any member of the group still runs. A zombie
// holds no port and no file, so it does not count. When ravel is PID 1 (a
// container without an init), orphans of the group are reparented to ravel
// and stay zombies until ravel reaps them: kill(-pgid, 0) would report the
// group alive forever, so those zombies are reaped here, by PID. The leader
// is left to exec.Cmd.Wait.
func groupAlive(pgid, leader int) bool {
	if !signalReachesGroup(pgid) {
		return false
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	self, running := os.Getpid(), false
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		state, ppid, group, ok := procStat(pid)
		if !ok || group != pgid {
			continue
		}
		if state != 'Z' {
			running = true
			continue
		}
		if ppid == self && pid != leader {
			_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
		}
	}
	return running
}

// procStat reads state, ppid and pgrp from /proc/<pid>/stat. The command
// name may hold spaces and parentheses, so fields count from the last ")".
func procStat(pid int) (byte, int, int, bool) {
	content, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, 0, false
	}
	text := string(content)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0, 0, 0, false
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 3 || len(fields[0]) == 0 {
		return 0, 0, 0, false
	}
	ppid, errParent := strconv.Atoi(fields[1])
	group, errGroup := strconv.Atoi(fields[2])
	return fields[0][0], ppid, group, errParent == nil && errGroup == nil
}
