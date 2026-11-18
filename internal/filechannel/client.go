package filechannel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"sync"

	"github.com/pkg/sftp"

	"wemanageit/internal/hostinfo"
)

// Client is Core's end of a file channel: a pkg/sftp client with
// concurrent reads and writes, and WeManageIt's extended requests.
type Client struct {
	*sftp.Client
	conn     io.ReadWriteCloser
	wmu      sync.Mutex
	mu       sync.Mutex
	waiting  map[uint32]chan []byte
	next     uint32
	done     chan struct{}
	shutOnce sync.Once
}

// NewClient starts the SFTP client over conn, the session the agent serves.
func NewClient(conn io.ReadWriteCloser) (*Client, error) {
	c := &Client{conn: conn, waiting: map[uint32]chan []byte{}, done: make(chan struct{})}
	toSFTP, fromAgent := io.Pipe()
	go c.demux(fromAgent)
	w := &clientWriter{c: c}
	w.f.emit = c.send
	sc, err := sftp.NewClientPipe(toSFTP, w, sftp.UseConcurrentReads(true), sftp.UseConcurrentWrites(true), sftp.MaxConcurrentRequestsPerFile(64))
	if err != nil {
		c.shutdown()
		return nil, err
	}
	c.Client = sc
	return c, nil
}

type clientWriter struct {
	c *Client
	f framer
}

func (w *clientWriter) Write(p []byte) (int, error) { return w.f.Write(p) }
func (w *clientWriter) Close() error                { w.c.shutdown(); return nil }

// send writes one whole packet to the agent.
func (c *Client) send(pkt []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.conn.Write(pkt)
	return err
}

// demux reads the agent's packets: answers to Core's own requests go to
// their callers, everything else to the SFTP client.
func (c *Client) demux(toSFTP *io.PipeWriter) {
	r := bufio.NewReaderSize(c.conn, 64<<10)
	var err error
	for {
		var pkt []byte
		if pkt, err = readPacket(r); err != nil {
			break
		}
		if id, own := answerID(pkt); own {
			c.mu.Lock()
			ch := c.waiting[id]
			delete(c.waiting, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- pkt
			}
			continue
		}
		if _, err = toSFTP.Write(pkt); err != nil {
			break
		}
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	toSFTP.CloseWithError(err)
	c.shutdown()
}

func (c *Client) shutdown() {
	c.shutOnce.Do(func() {
		_ = c.conn.Close()
		close(c.done)
	})
}

// Done is closed when the channel has ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends the channel.
func (c *Client) Close() error {
	if c.Client != nil {
		_ = c.Client.Close()
	}
	c.shutdown()
	return nil
}

func (c *Client) call(ctx context.Context, name string, req Request) (Reply, error) {
	body, _ := json.Marshal(req)
	ch := make(chan []byte, 1)
	c.mu.Lock()
	c.next++
	id := ownID | c.next&(ownID-1)
	c.waiting[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}
	if err := c.send(extendedRequest(id, name, body)); err != nil {
		forget()
		return Reply{}, errors.New("The file channel to the server closed")
	}
	select {
	case pkt := <-ch:
		r, err := decodeAnswer(pkt)
		if err != nil {
			return r, err
		}
		if r.Status != 0 {
			return r, &hostinfo.Error{Status: r.Status, Message: r.Message}
		}
		return r, nil
	case <-c.done:
		forget()
		return Reply{}, errors.New("The file channel to the server closed")
	case <-ctx.Done():
		forget()
		return Reply{}, ctx.Err()
	}
}

// Change makes a change other than a write: mkdir, rename, delete or chmod.
func (c *Client) Change(ctx context.Context, action, p string, ch hostinfo.Change) (*hostinfo.Entry, error) {
	r, err := c.call(ctx, ExtChange, Request{Action: action, Path: p, Change: ch})
	return r.Entry, err
}

// Commit puts a finished part file in place of p (hostinfo.Commit).
func (c *Client) Commit(ctx context.Context, part, p string, ch hostinfo.Change) (*hostinfo.Entry, error) {
	r, err := c.call(ctx, ExtCommit, Request{Part: part, Path: p, Change: ch})
	return r.Entry, err
}

// Hash returns the SHA-256 (hex) of length bytes of p from offset (all of
// it with a negative length) and how many bytes that was.
func (c *Client) Hash(ctx context.Context, p string, offset, length int64) (string, int64, error) {
	r, err := c.call(ctx, ExtHash, Request{Path: p, Offset: offset, Length: length})
	return r.SHA256, r.Size, err
}

// RemovePart removes an abandoned part file.
func (c *Client) RemovePart(ctx context.Context, part string) error {
	_, err := c.call(ctx, ExtAbort, Request{Part: part})
	return err
}

var statusText = regexp.MustCompile(`^sftp: ("(?:[^"\\]|\\.)*")`)

// HostError turns an SFTP error from the channel into a host error with the
// agent's message and an HTTP-style status.
func HostError(err error) error {
	var h *hostinfo.Error
	var se *sftp.StatusError
	switch {
	case err == nil, errors.As(err, &h):
		return err
	// pkg/sftp's client reports these two without the agent's message.
	case errors.Is(err, fs.ErrNotExist):
		return &hostinfo.Error{Status: 404, Message: "Path not found"}
	case errors.Is(err, fs.ErrPermission):
		return &hostinfo.Error{Status: 403, Message: "The agent cannot use this path, or a link in it leaves the host root"}
	case !errors.As(err, &se):
		return err
	}
	msg := "The server's agent refused: " + se.Error()
	if m := statusText.FindStringSubmatch(se.Error()); m != nil {
		if text, uerr := strconv.Unquote(m[1]); uerr == nil && text != "" {
			msg = text
		}
	}
	return &hostinfo.Error{Status: 400, Message: msg}
}

// Usage counts the bytes of the regular files and the entries below p,
// without following links; truncated says it stopped at MaxUsageEntries.
func (c *Client) Usage(ctx context.Context, p string) (size, entries int64, truncated bool, err error) {
	r, err := c.call(ctx, ExtUsage, Request{Path: p})
	return r.Size, r.Entries, r.Truncated, err
}
