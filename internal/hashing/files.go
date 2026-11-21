package hashing

import (
	"sync"
	"sync/atomic"

	"golang.org/x/sync/errgroup"

	"github.com/social-square/ravel/internal/inputs"
)

// HashLimit is how many files are read at once.
const HashLimit = 8

// FileDigest is one input file's relative path and content hash.
type FileDigest struct {
	Rel    string `json:"rel"`
	Digest string `json:"digest"`
}

// Result is the outcome of hashing a selection.
type Result struct {
	Files []FileDigest // in the selection's order
	Reads int64        // files actually read; the rest came from the memo
}

// HashFiles hashes every selected file, reusing the memo where it can and
// recording new digests in it. A symlink that is not followed contributes
// its target string instead of content.
func HashFiles(files []inputs.File, memo *Memo) (Result, error) {
	digests := make([]FileDigest, len(files))
	var reads atomic.Int64
	var memoMutex sync.Mutex
	group := errgroup.Group{}
	group.SetLimit(HashLimit)
	for index, file := range files {
		group.Go(func() error {
			digest, err := fileDigest(file, memo, &memoMutex, &reads)
			if err != nil {
				return err
			}
			digests[index] = FileDigest{Rel: file.Rel, Digest: digest.String()}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return Result{}, err
	}
	return Result{Files: digests, Reads: reads.Load()}, nil
}

func fileDigest(file inputs.File, memo *Memo, memoMutex *sync.Mutex, reads *atomic.Int64) (Digest, error) {
	if file.LinkTarget != "" {
		return String("symlink:" + file.LinkTarget), nil
	}
	// Stat again: the walk may be older than an edit made since (a task of
	// the same package that ran first, or a person), and the memo must be
	// judged against the file as it is now.
	stat, err := inputs.StatPath(file.Path, true)
	if err != nil {
		return Digest{}, err
	}
	memoMutex.Lock()
	digest, ok := memo.Reusable(file.Rel, stat)
	memoMutex.Unlock()
	if ok {
		return digest, nil
	}
	reads.Add(1)
	digest, err = File(file.Path)
	if err != nil {
		return Digest{}, err
	}
	memoMutex.Lock()
	memo.Remember(file.Rel, stat, digest)
	memoMutex.Unlock()
	return digest, nil
}
