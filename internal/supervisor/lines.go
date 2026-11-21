package supervisor

import (
	"bufio"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// Stream names an output stream.
type Stream string

const (
	Stdout Stream = "stdout"
	Stderr Stream = "stderr"
)

// maxLine bounds one output line; longer lines are split, never dropped.
const maxLine = 1 << 20

// lines decouples reading a task's pipes from delivering its lines: the
// readers drain the pipes as fast as data comes, and one deliverer calls
// onLine in order. A slow consumer (a paused terminal) then delays
// delivery but never stops the reading, so no output is lost when the
// readers are given a deadline.
type lines struct {
	mutex    sync.Mutex
	ready    *sync.Cond
	queue    []line
	open     int // readers still reading
	lastRead atomic.Int64
	onLine   func(Stream, string)
	drained  chan struct{} // closed once every queued line was delivered
}

type line struct {
	stream Stream
	text   string
}

func newLines(readers int, onLine func(Stream, string)) *lines {
	delivery := &lines{open: readers, onLine: onLine, drained: make(chan struct{})}
	delivery.ready = sync.NewCond(&delivery.mutex)
	delivery.lastRead.Store(time.Now().UnixNano())
	go delivery.deliver()
	return delivery
}

// read queues every line from reader until EOF or a read error.
func (delivery *lines) read(reader io.Reader, stream Stream) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLine)
	for scanner.Scan() {
		delivery.lastRead.Store(time.Now().UnixNano())
		delivery.mutex.Lock()
		delivery.queue = append(delivery.queue, line{stream, scanner.Text()})
		delivery.mutex.Unlock()
		delivery.ready.Signal()
	}
	if scanner.Err() == bufio.ErrTooLong {
		_, _ = io.Copy(io.Discard, reader)
	}
	delivery.mutex.Lock()
	delivery.open--
	delivery.mutex.Unlock()
	delivery.ready.Signal()
}

func (delivery *lines) deliver() {
	for {
		delivery.mutex.Lock()
		for len(delivery.queue) == 0 && delivery.open > 0 {
			delivery.ready.Wait()
		}
		if len(delivery.queue) == 0 {
			delivery.mutex.Unlock()
			close(delivery.drained)
			return
		}
		next := delivery.queue[0]
		delivery.queue = delivery.queue[1:]
		delivery.mutex.Unlock()
		delivery.onLine(next.stream, next.text)
	}
}

// quietFor is how long no data has arrived on any pipe.
func (delivery *lines) quietFor() time.Duration {
	return time.Since(time.Unix(0, delivery.lastRead.Load()))
}
