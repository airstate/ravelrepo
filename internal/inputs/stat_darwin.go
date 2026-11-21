package inputs

import (
	"io/fs"
	"syscall"
)

func platformFields(info fs.FileInfo, stat *Stat) {
	raw, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	stat.CtimeNs = raw.Ctimespec.Nano()
	stat.Inode = raw.Ino
	stat.Device = uint64(raw.Dev)
}
