package cache

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

var errUnsafePath = errors.New("archive path escapes the package")

type countingWriter struct {
	target io.Writer
	count  int64
}

func (writer *countingWriter) Write(data []byte) (int, error) {
	written, err := writer.target.Write(data)
	writer.count += int64(written)
	return written, err
}

// writeArchive writes files (package-relative) as a zstd-compressed tar and
// returns the compressed size. Symlinks are stored as links.
func writeArchive(target io.Writer, packageDir string, files []string) (int64, error) {
	counter := &countingWriter{target: target}
	encoder, err := zstd.NewWriter(counter)
	if err != nil {
		return 0, err
	}
	archive := tar.NewWriter(encoder)
	for _, rel := range files {
		if err := addFile(archive, packageDir, rel); err != nil {
			_ = encoder.Close()
			return 0, err
		}
	}
	if err := errors.Join(archive.Close(), encoder.Close()); err != nil {
		return 0, err
	}
	return counter.count, nil
}

func addFile(archive *tar.Writer, packageDir, rel string) error {
	absolute := filepath.Join(packageDir, filepath.FromSlash(rel))
	info, err := os.Lstat(absolute)
	if err != nil {
		return err
	}
	link := ""
	if info.Mode()&os.ModeSymlink != 0 {
		if link, err = os.Readlink(absolute); err != nil {
			return err
		}
	}
	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	header.Name = rel
	header.ModTime = time.Time{}
	header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
	header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(absolute)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(archive, file)
	return err
}

// extractArchive unpacks into staging and returns the package-relative paths
// it wrote. Absolute paths, ".." and any entry under a symlink from the same
// archive are refused, so a corrupt or hostile entry cannot write outside
// the package.
func extractArchive(archivePath, staging string) ([]string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder, err := zstd.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	reader := tar.NewReader(decoder)
	written, links := []string{}, []string{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return written, nil
		}
		if err != nil {
			return nil, err
		}
		rel, err := safeRel(header.Name, links)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(staging, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		switch header.Typeflag {
		case tar.TypeSymlink:
			if err := os.Symlink(header.Linkname, target); err != nil {
				return nil, err
			}
			links = append(links, rel)
		case tar.TypeReg:
			if err := writeRegular(target, reader, header.FileInfo().Mode().Perm()); err != nil {
				return nil, err
			}
		default:
			continue
		}
		written = append(written, rel)
	}
}

func safeRel(name string, links []string) (string, error) {
	cleaned := path.Clean(name)
	if path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned == "." {
		return "", errUnsafePath
	}
	if slices.ContainsFunc(links, func(link string) bool { return strings.HasPrefix(cleaned, link+"/") }) {
		return "", errUnsafePath
	}
	return cleaned, nil
}

func writeRegular(target string, source io.Reader, mode os.FileMode) error {
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, source)
	return errors.Join(copyErr, file.Close())
}

// swapIn moves each restored file over its old copy, so a reader sees the
// old file or the new one, never a missing one. Only then are old outputs
// that the entry does not contain deleted. Restored files get the current
// time, so mtime-based watchers (node --watch, Turbopack) see the change.
// makeParents creates rel's parent directories under packageDir. Anything
// in the way that is not a real directory, a stale output file or a
// symlink, is removed first: MkdirAll would fail on a file and follow a
// link out of the package.
func makeParents(packageDir, rel string) error {
	current := packageDir
	segments := strings.Split(path.Dir(rel), "/")
	for _, segment := range segments {
		if segment == "." {
			continue
		}
		current = filepath.Join(current, segment)
		info, err := os.Lstat(current)
		switch {
		case err == nil && info.IsDir():
			continue
		case err == nil:
			if err := os.Remove(current); err != nil {
				return err
			}
		case !os.IsNotExist(err):
			return err
		}
		if err := os.Mkdir(current, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func swapIn(staging, packageDir string, restored []string, globs []string) error {
	now := time.Now()
	keep := map[string]bool{}
	for _, rel := range restored {
		keep[rel] = true
		source := filepath.Join(staging, filepath.FromSlash(rel))
		target := filepath.Join(packageDir, filepath.FromSlash(rel))
		if err := makeParents(packageDir, rel); err != nil {
			return err
		}
		if info, err := os.Lstat(target); err == nil && info.IsDir() {
			if err := os.RemoveAll(target); err != nil {
				return err
			}
		}
		if err := os.Rename(source, target); err != nil {
			return err
		}
		if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
			_ = os.Chtimes(target, now, now)
		}
	}
	current, err := MatchOutputs(packageDir, globs)
	if err != nil {
		return err
	}
	for _, rel := range current {
		if !keep[rel] {
			if err := os.Remove(filepath.Join(packageDir, filepath.FromSlash(rel))); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
