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
	stat.CtimeNs = raw.Ctim.Nano()
	stat.Inode = raw.Ino
	stat.Device = raw.Dev
}
