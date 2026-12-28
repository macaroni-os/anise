/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// Max time to write a chunk to a client.
const clientWriteTimeout = 60 * time.Second

var errInterrupted = errors.New("download from the upstream interrupted")

// transfer is a download in progress. The bytes received from the upstream
// are written to the disk and every client reads them from the file as soon
// as they are available. A slow client or a client that closes the
// connection doesn't stop the download.
type transfer struct {
	mutex sync.Mutex
	cond  *sync.Cond

	name, file string

	// The cache of the repository is been cleaned after the start of the
	// download: the file isn't stored. Protected by the mutex of the server.
	discard bool

	fd   *os.File
	refs int

	// Number of valid responses received from the upstream. With a value
	// greater than 1 the file is been restarted.
	attempt int
	// Size of the file or -1 if it isn't defined by the upstream.
	size    int64
	written int64

	done  bool
	entry *Entry
	err   error
}

func newTransfer(file string) (*transfer, error) {
	fd, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	// The first reference is of the download.
	t := &transfer{fd: fd, refs: 1, size: -1}
	t.cond = sync.NewCond(&t.mutex)
	return t, nil
}

func (t *transfer) acquire() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.refs++
}

func (t *transfer) release() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.refs--
	if t.refs == 0 {
		t.fd.Close()
	}
}

// start is called when the upstream returns a valid response.
func (t *transfer) start(size int64) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.attempt++
	t.size = size
	t.written = 0
	t.cond.Broadcast()
}

// Write is called after the write of the same bytes in the file.
func (t *transfer) Write(p []byte) (int, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.written += int64(len(p))
	t.cond.Broadcast()
	return len(p), nil
}

func (t *transfer) finish(e *Entry, err error) {
	t.mutex.Lock()
	t.done = true
	t.entry = e
	t.err = err
	t.cond.Broadcast()
	t.mutex.Unlock()
	t.release()
}

// waitStart waits the first response of the upstream. The error of the
// upstream is returned before sending the headers to the client.
func (t *transfer) waitStart() error {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for t.attempt == 0 && !t.done {
		t.cond.Wait()
	}
	if t.done {
		return t.err
	}
	return nil
}

// wait waits the end of the download.
func (t *transfer) wait() (*Entry, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for !t.done {
		t.cond.Wait()
	}
	return t.entry, t.err
}

// next waits until there are bytes after the offset. It returns 0 at the end.
func (t *transfer) next(attempt int, offset int64) (int64, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for t.attempt == attempt && !t.done && t.written <= offset {
		t.cond.Wait()
	}
	if t.attempt != attempt {
		return 0, errInterrupted
	}
	if t.written > offset {
		return t.written - offset, nil
	}
	return 0, t.err
}

// sendTo writes the file to the client. In case of errors the response is
// incomplete and the connection must be closed by the caller.
func (t *transfer) sendTo(w http.ResponseWriter, body bool) error {
	t.mutex.Lock()
	attempt, size := t.attempt, t.size
	t.mutex.Unlock()

	w.Header().Set("Content-Type", "application/octet-stream")
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if !body {
		return nil
	}

	ctrl := http.NewResponseController(w)
	buf := make([]byte, 64*1024)
	offset := int64(0)
	for {
		available, err := t.next(attempt, offset)
		if err != nil {
			return err
		}
		if available == 0 {
			return nil
		}

		n, _ := t.fd.ReadAt(buf[:min(available, int64(len(buf)))], offset)
		if n == 0 {
			return errInterrupted
		}
		// The bytes just read could be of a new attempt.
		t.mutex.Lock()
		restarted := t.attempt != attempt
		t.mutex.Unlock()
		if restarted {
			return errInterrupted
		}

		ctrl.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
		_, err = w.Write(buf[:n])
		if err != nil {
			return err
		}
		ctrl.Flush()
		offset += int64(n)
	}
}
