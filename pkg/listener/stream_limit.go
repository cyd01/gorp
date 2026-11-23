package listener

import (
	"errors"
	"io"
	"net"
	"sync"
)

var errStreamLimitExceeded = errors.New("stream byte limit exceeded")

type streamBudget struct {
	mu        sync.Mutex
	remaining int64
}

func (b *streamBudget) allow(size int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if int64(size) > b.remaining {
		allowed := int(b.remaining)
		b.remaining = 0
		return allowed, true
	}
	b.remaining -= int64(size)
	return size, b.remaining == 0
}

func copyDuplex(client, upstream net.Conn, maxBytes int64, clientReader io.Reader) {
	if clientReader == nil {
		clientReader = client
	}
	if maxBytes <= 0 {
		done := make(chan struct{})
		go func() {
			_, _ = io.Copy(upstream, clientReader)
			closeWrite(upstream)
			close(done)
		}()
		_, _ = io.Copy(client, upstream)
		closeWrite(client)
		<-done
		return
	}

	budget := &streamBudget{remaining: maxBytes}
	done := make(chan error, 2)
	go func() {
		err := copyWithStreamBudget(upstream, clientReader, budget)
		closeWrite(upstream)
		done <- err
	}()
	go func() {
		err := copyWithStreamBudget(client, upstream, budget)
		closeWrite(client)
		done <- err
	}()

	if err := <-done; err != nil {
		_ = client.Close()
		_ = upstream.Close()
	}
	if err := <-done; err != nil {
		_ = client.Close()
		_ = upstream.Close()
	}
}

func copyWithStreamBudget(dst io.Writer, src io.Reader, budget *streamBudget) error {
	buffer := make([]byte, 32*1024)
	for {
		read, readErr := src.Read(buffer)
		if read > 0 {
			allowed, exceeded := budget.allow(read)
			if allowed > 0 {
				written := 0
				for written < allowed {
					n, writeErr := dst.Write(buffer[written:allowed])
					written += n
					if writeErr != nil {
						return writeErr
					}
					if n == 0 {
						return io.ErrShortWrite
					}
				}
			}
			if exceeded {
				return errStreamLimitExceeded
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}
