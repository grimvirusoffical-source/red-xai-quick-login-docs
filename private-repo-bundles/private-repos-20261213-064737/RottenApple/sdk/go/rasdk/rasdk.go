// Package rasdk is the in-app SDK for Go apps started by the Rotten Apple launcher (docs/SDK_LEVELS.md).
//
// The launcher puts RA_LAUNCHER_SOCK (a private unix socket) and RA_LAUNCH_TOKEN in the app's
// environment. The protocol is JSON-RPC 2.0, one message per line; the first call must be ra.hello with
// the token. The launcher holds every key and token: the app never sees them, and it can only use the
// services its signed manifest declared, the store approved, and its developer has unlocked.
//
// Every service is a thin typed wrapper over Call; methods of services this launcher does not implement
// return an *Error with Code ErrNotImplemented.
package rasdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
)

// Error codes the launcher answers with (launcher/host.go).
const (
	ErrParse          = -32700
	ErrInvalid        = -32600
	ErrNoMethod       = -32601
	ErrParams         = -32602
	ErrNotDeclared    = -32001 // the service is not declared, approved or unlocked for this app
	ErrBadToken       = -32002
	ErrForbidden      = -32003
	ErrNotImplemented = -32004
	ErrRate           = -32005
	ErrNotAvailable   = -32006 // e.g. no store signed in
	ErrRefused        = -32007
)

// Error is a JSON-RPC error from the launcher.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("launcher error %d: %s", e.Code, e.Message) }

// IsCode reports whether err is a launcher error with that code.
func IsCode(err error, code int) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// Event is a message the launcher pushes (settings.onChange, window.exitRequested, ...).
type Event struct {
	Method string
	Params json.RawMessage
}

// Hello is the launcher's answer to ra.hello.
type Hello struct {
	Protocol int      `json:"protocol"`
	Launcher string   `json:"launcher"`
	App      string   `json:"app"`
	Services []string `json:"services"` // what this session will answer
	Build    int      `json:"build"`
}

// Client is one connection to the launcher. It is safe for concurrent use.
type Client struct {
	conn    net.Conn
	wmu     sync.Mutex
	mu      sync.Mutex
	next    int
	pending map[string]chan reply
	events  chan Event
	closed  chan struct{}
	err     error
	Hello   Hello
}

type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

// ErrNotLaunched means the app was not started by the launcher (no RA_LAUNCHER_SOCK).
var ErrNotLaunched = errors.New("rasdk: not started by the Rotten Apple launcher (RA_LAUNCHER_SOCK is not set)")

// Connect dials the launcher from the environment and says hello.
func Connect(ctx context.Context) (*Client, error) {
	sock, tok := os.Getenv("RA_LAUNCHER_SOCK"), os.Getenv("RA_LAUNCH_TOKEN")
	if sock == "" || tok == "" {
		return nil, ErrNotLaunched
	}
	return Dial(ctx, sock, tok)
}

// Dial connects to an explicit socket and token (tests, tools).
func Dial(ctx context.Context, sock, token string) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, pending: map[string]chan reply{}, events: make(chan Event, 64), closed: make(chan struct{})}
	go c.readLoop()
	if err := c.Call(ctx, "ra.hello", map[string]string{"token": token}, &c.Hello); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// Events delivers pushed messages. Read it or events are dropped once 64 are waiting.
func (c *Client) Events() <-chan Event { return c.events }

// Close hangs up.
func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) readLoop() {
	defer close(c.closed)
	sc := bufio.NewScanner(c.conn)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			reply
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Method != "" && (len(m.ID) == 0 || string(m.ID) == "null") {
			select {
			case c.events <- Event{Method: m.Method, Params: m.Params}:
			default:
			}
			continue
		}
		c.mu.Lock()
		ch := c.pending[string(m.ID)]
		delete(c.pending, string(m.ID))
		c.mu.Unlock()
		if ch != nil {
			ch <- m.reply
		}
	}
	c.mu.Lock()
	c.err = errors.New("rasdk: the launcher closed the connection")
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

// Call sends one request and decodes the result into out (nil = ignore).
func (c *Client) Call(ctx context.Context, method string, params, out interface{}) error {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.err
	}
	c.next++
	id := strconv.Itoa(c.next)
	ch := make(chan reply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	msg := map[string]interface{}{"jsonrpc": "2.0", "id": c.next, "method": method}
	if params != nil {
		msg["params"] = params
	}
	b, _ := json.Marshal(msg)
	c.wmu.Lock()
	_, err := c.conn.Write(append(b, '\n'))
	c.wmu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case r, ok := <-ch:
		if !ok {
			return errors.New("rasdk: the launcher closed the connection")
		}
		if r.Error != nil {
			return r.Error
		}
		if out != nil && len(r.Result) > 0 {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	}
}
