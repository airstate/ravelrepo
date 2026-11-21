package inputs

import (
	"io/fs"
	"os"
)

// Stat is the change-detection view of a file. Ctime matters because tools
// such as tar -x, rsync -a and cp -p restore an old mtime onto new content,
// while ctime cannot be set from user space.
type Stat struct {
	Size    int64
	MtimeNs int64
	CtimeNs int64
	Inode   uint64
	Device  uint64
	Mode    fs.FileMode
}

// ChangedNs is the later of mtime and ctime.
func (stat Stat) ChangedNs() int64 { return max(stat.MtimeNs, stat.CtimeNs) }

// StatPath stats a path, following a final symlink when follow is set.
func StatPath(path string, follow bool) (Stat, error) {
	stat := os.Lstat
	if follow {
		stat = os.Stat
	}
	info, err := stat(path)
	if err != nil {
		return Stat{}, err
	}
	return fromInfo(info), nil
}

func fromInfo(info fs.FileInfo) Stat {
	result := Stat{Size: info.Size(), MtimeNs: info.ModTime().UnixNano(), Mode: info.Mode()}
	platformFields(info, &result)
	if result.CtimeNs == 0 {
		result.CtimeNs = result.MtimeNs
	}
	return result
}
