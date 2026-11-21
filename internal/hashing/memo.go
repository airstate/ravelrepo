package hashing

import (
	"bytes"
	"encoding/gob"
	"os"
	"path/filepath"

	"github.com/google/renameio/v2"

	"github.com/social-square/ravel/internal/inputs"
)

// memoVersion changes whenever the memo's encoding or meaning changes; an
// older file is ignored, never misread.
const memoVersion = 1

// MemoEntry is what the memo remembers about one file.
type MemoEntry struct {
	Size    int64
	MtimeNs int64
	CtimeNs int64
	Inode   uint64
	Digest  Digest
}

// Memo is one package's file-hash memo, like git's index: a file whose
// stat matches its entry is not read again.
type Memo struct {
	Version     int
	WrittenAtNs int64 // on the marker clock, see Reusable
	Entries     map[string]MemoEntry

	// remembered lists the entries hashed in this run; not saved.
	remembered map[string]bool
}

// NewMemo returns an empty memo.
func NewMemo() *Memo {
	return &Memo{Version: memoVersion, Entries: map[string]MemoEntry{}}
}

// LoadMemo reads a memo; a missing, unreadable or older file gives an empty one.
func LoadMemo(path string) *Memo {
	data, err := os.ReadFile(path)
	if err != nil {
		return NewMemo()
	}
	memo := &Memo{}
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(memo); err != nil || memo.Version != memoVersion || memo.Entries == nil {
		return NewMemo()
	}
	return memo
}

// Save writes the memo atomically, stamped with writtenAtNs.
func (memo *Memo) Save(path string, writtenAtNs int64) error {
	// An entry that was racy under the old write time and was not read
	// again in this run would look settled under the new one: drop it, so
	// it is read next time (git's racy-index rule).
	for rel, entry := range memo.Entries {
		racy := entry.MtimeNs >= memo.WrittenAtNs || entry.CtimeNs >= memo.WrittenAtNs
		if racy && !memo.remembered[rel] {
			delete(memo.Entries, rel)
		}
	}
	memo.WrittenAtNs = writtenAtNs
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(memo); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return renameio.WriteFile(path, buffer.Bytes(), 0o644)
}

// Reusable returns the remembered digest when the file's stat matches and
// the entry is not racy. An entry is racy when the file's mtime or ctime is
// not older than the memo's write time: an edit within the same timestamp
// tick as the last hash would otherwise go unseen.
func (memo *Memo) Reusable(rel string, stat inputs.Stat) (Digest, bool) {
	entry, ok := memo.Entries[rel]
	if !ok {
		return Digest{}, false
	}
	matches := entry.Size == stat.Size && entry.MtimeNs == stat.MtimeNs && entry.CtimeNs == stat.CtimeNs && entry.Inode == stat.Inode
	racy := stat.MtimeNs >= memo.WrittenAtNs || stat.CtimeNs >= memo.WrittenAtNs
	if !matches || racy {
		return Digest{}, false
	}
	return entry.Digest, true
}

// Remember records a freshly computed digest.
func (memo *Memo) Remember(rel string, stat inputs.Stat, digest Digest) {
	if memo.remembered == nil {
		memo.remembered = map[string]bool{}
	}
	memo.remembered[rel] = true
	memo.Entries[rel] = MemoEntry{Size: stat.Size, MtimeNs: stat.MtimeNs, CtimeNs: stat.CtimeNs, Inode: stat.Inode, Digest: digest}
}

// Forget drops one entry, so the file is read again.
func (memo *Memo) Forget(rel string) { delete(memo.Entries, rel) }

// Prune drops entries for files that are no longer inputs.
func (memo *Memo) Prune(keep map[string]bool) {
	for rel := range memo.Entries {
		if !keep[rel] {
			delete(memo.Entries, rel)
		}
	}
}
