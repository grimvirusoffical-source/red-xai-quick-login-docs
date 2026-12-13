// Package e2e drives headless Chrome over the DevTools protocol (no chromedp/puppeteer dependency).
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// FindChrome returns a Chrome/Chromium binary (CHROME_BIN first) or "".
func FindChrome() string {
	if p := os.Getenv("CHROME_BIN"); p != "" {
		return p
	}
	for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// Browser is one headless Chrome with one page.
type Browser struct {
	cmd     *exec.Cmd
	conn    *websocket.Conn
	mu      sync.Mutex
	nextID  int
	waiting map[int]chan cdpMsg
	evMu    sync.Mutex
	events  []cdpMsg
	dir     string
}

type cdpMsg struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Launch starts Chrome with a throwaway profile.
func Launch(ctx context.Context, bin string) (*Browser, error) {
	dir, err := os.MkdirTemp("", "rxa-chrome-")
	if err != nil {
		return nil, err
	}
	args := []string{"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir, "--no-first-run",
		"--no-default-browser-check", "--disable-gpu", "--disable-extensions", "--disable-dev-shm-usage", "--window-size=1200,900"}
	if os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	cmd := exec.Command(bin, append(args, "about:blank")...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b := &Browser{cmd: cmd, waiting: map[int]chan cdpMsg{}, dir: dir}
	port := ""
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if f, err := os.Open(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			sc := bufio.NewScanner(f)
			if sc.Scan() {
				port = strings.TrimSpace(sc.Text())
			}
			f.Close()
			if port != "" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if port == "" {
		b.Close()
		return nil, errors.New("chrome did not start (no DevToolsActivePort)")
	}
	var targets []struct{ Type, WebSocketDebuggerURL string }
	for i := 0; i < 50; i++ {
		res, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err == nil {
			_ = json.NewDecoder(res.Body).Decode(&targets)
			res.Body.Close()
		}
		if len(targets) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	ws := ""
	for _, t := range targets {
		if t.Type == "page" {
			ws = t.WebSocketDebuggerURL
			break
		}
	}
	if ws == "" {
		b.Close()
		return nil, errors.New("no page target")
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, ws, nil)
	if err != nil {
		b.Close()
		return nil, err
	}
	b.conn = conn
	go b.read()
	for _, m := range []string{"Page.enable", "Runtime.enable", "Log.enable"} {
		if _, err := b.Call(m, nil); err != nil {
			b.Close()
			return nil, err
		}
	}
	return b, nil
}

func (b *Browser) read() {
	for {
		var m cdpMsg
		if err := b.conn.ReadJSON(&m); err != nil {
			b.mu.Lock()
			for id, ch := range b.waiting {
				close(ch)
				delete(b.waiting, id)
			}
			b.mu.Unlock()
			return
		}
		if m.ID != 0 {
			b.mu.Lock()
			ch := b.waiting[m.ID]
			delete(b.waiting, m.ID)
			b.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		b.evMu.Lock()
		b.events = append(b.events, m)
		b.evMu.Unlock()
	}
}

// Call sends one CDP command.
func (b *Browser) Call(method string, params any) (json.RawMessage, error) {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	ch := make(chan cdpMsg, 1)
	b.waiting[id] = ch
	err := b.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, errors.New("connection closed")
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-time.After(30 * time.Second):
		return nil, fmt.Errorf("%s: timeout", method)
	}
}

// Eval runs JS (promises awaited) and decodes the value into out (may be nil).
func (b *Browser) Eval(js string, out any) error {
	raw, err := b.Call("Runtime.evaluate", map[string]any{"expression": js, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		return err
	}
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return fmt.Errorf("js error: %s %s", r.ExceptionDetails.Text, r.ExceptionDetails.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// WaitFor polls a JS boolean expression.
func (b *Browser) WaitFor(js string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var ok bool
		err := b.Eval("!!("+js+")", &ok)
		if err == nil && ok {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("waiting for %s: %v", js, err)
			}
			return fmt.Errorf("timed out waiting for %s", js)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Navigate loads url and waits for the document to finish loading.
func (b *Browser) Navigate(url string) error {
	if _, err := b.Call("Page.navigate", map[string]any{"url": url}); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	return b.WaitFor(`document.readyState === "complete" && location.href !== "about:blank"`, 20*time.Second)
}

// ConsoleProblems returns console errors, exceptions and CSP reports seen so far.
func (b *Browser) ConsoleProblems() []string {
	b.evMu.Lock()
	defer b.evMu.Unlock()
	var out []string
	for _, e := range b.events {
		switch e.Method {
		case "Runtime.exceptionThrown":
			out = append(out, "exception: "+string(e.Params))
		case "Log.entryAdded":
			var p struct {
				Entry struct{ Level, Text, Source string } `json:"entry"`
			}
			_ = json.Unmarshal(e.Params, &p)
			if p.Entry.Level == "error" || strings.Contains(p.Entry.Text, "Content Security Policy") {
				out = append(out, p.Entry.Source+": "+p.Entry.Text)
			}
		case "Runtime.consoleAPICalled":
			var p struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(e.Params, &p)
			if p.Type == "error" {
				out = append(out, "console.error: "+string(e.Params))
			}
		}
	}
	return out
}

// Close stops Chrome and removes the profile.
func (b *Browser) Close() {
	if b.conn != nil {
		_ = b.conn.Close()
	}
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_, _ = b.cmd.Process.Wait()
	}
	if b.dir != "" {
		_ = os.RemoveAll(b.dir)
	}
}
