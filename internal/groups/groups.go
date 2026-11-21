// Package groups records every live task process group, one file per
// group, so a later ravel can find groups that outlived the ravel that
// started them (macOS has no Pdeathsig) and rav clean can stop them.
package groups

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/supervisor"
)

// Record is one task group and the ravel that owns it. Start times tell a
// live process from one that reused its PID (after a container restart).
type Record struct {
	Schema        string `json:"schema"`
	Task          string `json:"task"`
	Pgid          int    `json:"pgid"`
	LeaderStartMs int64  `json:"leaderStartMs"`
	OwnerPid      int    `json:"ownerPid"`
	OwnerStartMs  int64  `json:"ownerStartMs"`
}

var (
	selfOnce    sync.Once
	selfStartMs int64
)

func ownStartMs() int64 {
	selfOnce.Do(func() { selfStartMs = startMs(os.Getpid()) })
	return selfStartMs
}

// startMs is a process's start time, or 0 when it does not exist.
func startMs(pid int) int64 {
	proc, err := process.NewProcess(int32(pid))
	if err != nil {
		return 0
	}
	created, err := proc.CreateTime()
	if err != nil {
		return 0
	}
	return created
}

// Track records a group until done closes (the supervisor closes it once
// the group is empty).
func Track(dir, task string, pgid int, done <-chan struct{}) {
	path := filepath.Join(dir, strconv.Itoa(pgid)+".json")
	record := Record{
		Schema: "ravel/group@1", Task: task, Pgid: pgid, LeaderStartMs: startMs(pgid),
		OwnerPid: os.Getpid(), OwnerStartMs: ownStartMs(),
	}
	if lock.WriteJSON(path, record) != nil {
		return
	}
	go func() {
		<-done
		_ = os.Remove(path)
	}()
}

// List reads every record, sorted by task.
func List(dir string) []Record {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	records := []Record{}
	for _, entry := range entries {
		record := Record{}
		if lock.ReadJSON(filepath.Join(dir, entry.Name()), &record) == nil && record.Pgid > 0 {
			records = append(records, record)
		}
	}
	slices.SortFunc(records, func(a, b Record) int {
		if a.Task == b.Task {
			return a.Pgid - b.Pgid
		}
		return map[bool]int{true: -1, false: 1}[a.Task < b.Task]
	})
	return records
}

// Forget deletes a record.
func Forget(dir string, record Record) {
	_ = os.Remove(filepath.Join(dir, strconv.Itoa(record.Pgid)+".json"))
}

// OwnerAlive reports whether the ravel that started the group still runs.
func (record Record) OwnerAlive() bool {
	started := startMs(record.OwnerPid)
	return started != 0 && started == record.OwnerStartMs
}

// GroupAlive reports whether the group still has running members that are
// ours: a leader with the recorded start time, or no leader at all (its
// grandchildren keep the group, and its ID, alive). Zombies do not count.
func (record Record) GroupAlive() bool {
	if !supervisor.GroupRunning(record.Pgid) {
		return false
	}
	leader := startMs(record.Pgid)
	return leader == 0 || leader == record.LeaderStartMs
}

// Orphans are the live groups whose ravel has gone.
func Orphans(dir string) []Record {
	found := []Record{}
	for _, record := range List(dir) {
		switch {
		case record.OwnerAlive():
		case record.GroupAlive():
			found = append(found, record)
		default:
			Forget(dir, record)
		}
	}
	return found
}

// Stop sends SIGINT to the group, then SIGKILL after grace, and waits
// until it is empty. It reports whether the group had to be killed.
func Stop(record Record, grace time.Duration) bool {
	_ = syscall.Kill(-record.Pgid, syscall.SIGINT)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !record.GroupAlive() {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(-record.Pgid, syscall.SIGKILL)
	for record.GroupAlive() && time.Now().Before(deadline.Add(5*time.Second)) {
		time.Sleep(20 * time.Millisecond)
	}
	return true
}
