package server

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultStdioDrainTimeout = 30 * time.Second

type nopCloserWriter struct {
	io.Writer
}

func (nopCloserWriter) Close() error { return nil }

// drainingIOTransport wraps an mcp.IOTransport so that EOF on stdin waits for
// in-flight JSON-RPC call responses to be written before propagating EOF to the SDK.
type drainingIOTransport struct {
	reader        io.ReadCloser
	writer        io.WriteCloser
	drainTimeout  time.Duration
	maxLineLength int
}

func (t *drainingIOTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	inner, err := (&mcp.IOTransport{
		Reader:        t.reader,
		Writer:        t.writer,
		MaxLineLength: t.maxLineLength,
	}).Connect(ctx)
	if err != nil {
		return nil, err
	}
	timeout := t.drainTimeout
	if timeout <= 0 {
		timeout = defaultStdioDrainTimeout
	}
	return &drainingIOConn{
		inner:        inner,
		drainTimeout: timeout,
		pending:      make(map[jsonrpc.ID]struct{}),
		drained:      make(chan struct{}),
		closed:       make(chan struct{}),
	}, nil
}

type drainingIOConn struct {
	inner        mcp.Connection
	drainTimeout time.Duration

	mu        sync.Mutex
	pending   map[jsonrpc.ID]struct{}
	eofSeen   bool
	drained   chan struct{}
	closed    chan struct{}
	drainOnce sync.Once
	closeOnce sync.Once
}

func (c *drainingIOConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.inner.Read(ctx)
	if err == nil {
		if req, ok := msg.(*jsonrpc.Request); ok && req.ID.IsValid() {
			c.mu.Lock()
			c.pending[req.ID] = struct{}{}
			c.mu.Unlock()
		}
		return msg, nil
	}

	if errors.Is(err, io.EOF) {
		c.mu.Lock()
		c.eofSeen = true
		remaining := len(c.pending)
		c.mu.Unlock()

		if remaining > 0 {
			timer := time.NewTimer(c.drainTimeout)
			defer timer.Stop()
			select {
			case <-c.drained:
			case <-c.closed:
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		return nil, io.EOF
	}

	return nil, err
}

func (c *drainingIOConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	err := c.inner.Write(ctx, msg)
	if resp, ok := msg.(*jsonrpc.Response); ok && resp.ID.IsValid() {
		c.mu.Lock()
		delete(c.pending, resp.ID)
		if c.eofSeen && len(c.pending) == 0 {
			c.drainOnce.Do(func() {
				close(c.drained)
			})
		}
		c.mu.Unlock()
	}
	return err
}

func (c *drainingIOConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
	})
	return c.inner.Close()
}

func (c *drainingIOConn) SessionID() string {
	return c.inner.SessionID()
}

// RunIO runs the MCP server over the provided reader/writer streams, draining
// in-flight responses when r reaches EOF before exiting.
func (s *Server) RunIO(ctx context.Context, r io.ReadCloser, w io.WriteCloser) error {
	s.logger.Info("starting mcp server", "transport", "stdio", "name", s.name, "version", s.version)
	err := s.mcp.Run(ctx, &drainingIOTransport{
		reader:        r,
		writer:        w,
		drainTimeout:  defaultStdioDrainTimeout,
		maxLineLength: int(min(s.maxRequestBodyBytes, int64(math.MaxInt))),
	})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// RunStdio runs the MCP server over standard input/output.
// Callers must ensure all application logs go strictly to stderr.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.RunIO(ctx, os.Stdin, nopCloserWriter{os.Stdout})
}
