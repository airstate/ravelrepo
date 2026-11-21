package supervisor

// groupAlive reports whether any member of the group is left. On macOS
// ravel never runs as PID 1, so orphaned zombies are reaped by launchd.
func groupAlive(pgid, _ int) bool { return signalReachesGroup(pgid) }
