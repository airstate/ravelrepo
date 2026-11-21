// Package hashing computes content hashes, the per-package hash memo and the
// canonical task hash. xxh3-128 detects changes; it is not a security
// boundary.
package hashing

import (
	"encoding/hex"
	"io"
	"os"

	"github.com/zeebo/xxh3"
)

// Digest is a 128-bit content hash.
type Digest [16]byte

// String returns the digest in hex.
func (digest Digest) String() string { return hex.EncodeToString(digest[:]) }

// IsZero reports whether the digest is unset.
func (digest Digest) IsZero() bool { return digest == Digest{} }

// Bytes hashes a byte slice.
func Bytes(data []byte) Digest { return xxh3.Hash128(data).Bytes() }

// String hashes a string.
func String(text string) Digest { return xxh3.HashString128(text).Bytes() }

// File hashes a file's content by streaming it.
func File(path string) (Digest, error) {
	file, err := os.Open(path)
	if err != nil {
		return Digest{}, err
	}
	defer file.Close()
	hasher := xxh3.New128()
	if _, err := io.Copy(hasher, file); err != nil {
		return Digest{}, err
	}
	return hasher.Sum128().Bytes(), nil
}
