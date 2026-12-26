package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The limits of what a server may send, and of what waits for it.
const (
	maxMessage = 16 << 20
	maxHeader  = 4 << 10
	maxHeaders = 16
	maxPending = 32
	maxQueued  = 64
)

// sendable are all the methods that FoxTerm calls a server with. Among what is left out is
// workspace/executeCommand, with which a server runs the code generators and tests of a project.
var sendable = []string{
	"initialize", "initialized", "shutdown", "exit",
	"textDocument/didOpen", "textDocument/didChange", "textDocument/didClose",
	"textDocument/definition", "textDocument/hover", "textDocument/diagnostic",
	"workspace/didChangeWatchedFiles", "$/cancelRequest",
}

var (
	errMessage = errors.New("The language server sent something that is not valid.")
	errStuck   = errors.New("The language server does not take what is sent to it.")
	errBusy    = errors.New("The language server is busy. Try again.")
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// conn is the JSON-RPC connection with one server.
type conn struct {
	queue chan []byte
	// done is closed when the connection has failed. err then says why.
	done chan struct{}
	// asked is told the method of each request of the server.
	asked func(method string)
	// failed is called once.
	failed func(error)

	mu      sync.Mutex
	next    int64
	pending map[int64]chan message
	err     error
}

func newConn(r io.Reader, w io.WriteCloser, asked func(string), failed func(error)) *conn {
	c := &conn{
		queue: make(chan []byte, maxQueued), done: make(chan struct{}),
		asked: asked, failed: failed, pending: map[int64]chan message{},
	}
	go c.writeAll(w)
	go c.readAll(r)
	return c
}

func (c *conn) writeAll(w io.WriteCloser) {
	defer w.Close()
	for {
		select {
		case <-c.done:
			return
		case body := <-c.queue:
			if body == nil { // closeInput
				return
			}
			_, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(body))
			if err == nil {
				_, err = w.Write(body)
			}
			if err != nil {
				c.fail(errStopped)
				return
			}
		}
	}
}

// closeInput closes the input of the server once everything has been written.
func (c *conn) closeInput() {
	select {
	case c.queue <- nil:
	default:
	}
}

func (c *conn) readAll(r io.Reader) {
	// Only here, because on Windows closing a pipe waits for the read of it to end.
	if closer, ok := r.(io.Closer); ok {
		defer closer.Close()
	}
	br := bufio.NewReaderSize(r, maxHeader)
	for {
		m, err := readMessage(br)
		if err != nil {
			c.fail(err)
			return
		}
		switch {
		case m.Method != "" && m.ID != nil:
			c.answer(m)
		case m.Method != "":
			// Errors are asked for, so what a server sends by itself is not used.
		case m.ID != nil:
			id, err := strconv.ParseInt(string(m.ID), 10, 64)
			if err != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

// readMessage returns errStopped at the end of the output, and errMessage for anything else than a
// message within the limits.
func readMessage(br *bufio.Reader) (message, error) {
	length := -1
	for headers := 0; ; headers++ {
		// ReadSlice fails if a line is longer than the buffer.
		line, err := br.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull), headers > maxHeaders:
			return message{}, errMessage
		case err != nil:
			return message{}, errStopped
		}
		text := strings.TrimSpace(string(line))
		if text == "" {
			break
		}
		if name, value, ok := strings.Cut(text, ":"); ok && strings.EqualFold(name, "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n <= 0 || n > maxMessage {
				return message{}, errMessage
			}
			length = n
		}
	}
	if length < 0 {
		return message{}, errMessage
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(br, body); err != nil {
		return message{}, errStopped
	}
	var m message
	if json.Unmarshal(body, &m) != nil {
		return message{}, errMessage
	}
	return m, nil
}

// answer replies to a request of the server. Nothing that it asks for is done.
func (c *conn) answer(m message) {
	reply := message{JSONRPC: "2.0", ID: m.ID}
	switch m.Method {
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create",
		"window/showMessageRequest", "workspace/diagnostic/refresh":
		reply.Result = json.RawMessage("null")
	case "workspace/applyEdit":
		reply.Result = json.RawMessage(`{"applied":false}`)
	case "window/showDocument":
		reply.Result = json.RawMessage(`{"success":false}`)
	default:
		reply.Error = &rpcError{Code: -32601, Message: "not supported"}
	}
	if body, err := json.Marshal(reply); err == nil {
		c.enqueue(body)
	}
	c.asked(m.Method)
}

func (c *conn) enqueue(body []byte) bool {
	select {
	case c.queue <- body:
		return true
	default:
		c.fail(errStuck)
		return false
	}
}

func (c *conn) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	c.pending = map[int64]chan message{}
	close(c.done)
	c.mu.Unlock()
	c.failed(err)
}

func (c *conn) error() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *conn) send(id json.RawMessage, method string, params any) error {
	if !slices.Contains(sendable, method) {
		return fmt.Errorf("FoxTerm does not send %q to a language server.", method)
	}
	m := message{JSONRPC: "2.0", ID: id, Method: method}
	if params != nil {
		body, err := json.Marshal(params)
		if err != nil {
			return err
		}
		m.Params = body
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := c.error(); err != nil {
		return err
	}
	if !c.enqueue(body) {
		return errStuck
	}
	return nil
}

// notify sends a message without an answer. Without params, pass nil.
func (c *conn) notify(method string, params any) error { return c.send(nil, method, params) }

// request sends a request, and returns how to wait for its result. The wait tells the server to stop
// working on it if ctx ends first.
func (c *conn) request(method string, params any) (func(context.Context, any) error, error) {
	c.mu.Lock()
	if c.err != nil {
		defer c.mu.Unlock()
		return nil, c.err
	}
	if len(c.pending) >= maxPending {
		c.mu.Unlock()
		return nil, errBusy
	}
	c.next++
	id := c.next
	ch := make(chan message, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	if err := c.send(json.RawMessage(strconv.FormatInt(id, 10)), method, params); err != nil {
		forget()
		return nil, err
	}
	return func(ctx context.Context, result any) error {
		select {
		case m := <-ch:
			switch {
			case m.Error != nil:
				return fmt.Errorf("The language server could not answer: %s", shorten(m.Error.Message, 300))
			case result == nil || m.Result == nil:
				return nil
			case json.Unmarshal(m.Result, result) != nil:
				return errMessage
			}
			return nil
		case <-c.done:
			return c.error()
		case <-ctx.Done():
			forget()
			_ = c.notify("$/cancelRequest", map[string]any{"id": id})
			return ctx.Err()
		}
	}, nil
}

func (c *conn) call(ctx context.Context, method string, params, result any) error {
	wait, err := c.request(method, params)
	if err != nil {
		return err
	}
	return wait(ctx, result)
}
