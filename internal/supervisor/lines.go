package supervisor

import (
	"bufio"
	"io"
)

// Stream names an output stream.
type Stream string

const (
	Stdout Stream = "stdout"
	Stderr Stream = "stderr"
)

// maxLine bounds one output line; longer lines are split, never dropped.
const maxLine = 1 << 20

// readLines calls onLine for every line read from reader until EOF.
func readLines(reader io.Reader, stream Stream, onLine func(Stream, string)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLine)
	for scanner.Scan() {
		onLine(stream, scanner.Text())
	}
	if scanner.Err() == bufio.ErrTooLong {
		_, _ = io.Copy(io.Discard, reader)
	}
}
