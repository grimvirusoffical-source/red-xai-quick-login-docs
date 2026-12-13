package webui_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A minimal Chrome DevTools Protocol client, enough to drive the UI in headless Chrome:
// evaluate script, wait for a condition, take a screenshot, and collect console errors.

func chromePath() string {
	if p := os.Getenv("RA_CHROME"); p != "" {
		return p
	}
	for _, n := range []string{"/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser", "google-chrome", "chromium"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

type browser struct {
	t      *testing.T
	cmd    *exec.Cmd
	conn   *websocket.Conn
	wmu    sync.Mutex
	mu     sync.Mutex
	nextID int
	waits  map[int]chan json.RawMessage
	errs   []string
}

func launch(t *testing.T) *browser {
	t.Helper()
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome found; set RA_CHROME to run the browser smoke test")
	}
	dir, err := os.MkdirTemp("", "ra-chrome-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage", "--no-first-run", "--autoplay-policy=no-user-gesture-required", "--no-default-browser-check",
		"--remote-debugging-port=0", "--user-data-dir="+dir, "--window-size=1280,900", "about:blank")
	setpgid(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, cmd: cmd, waits: map[int]chan json.RawMessage{}}
	t.Cleanup(func() {
		killGroup(cmd)
		cmd.Wait()
		for i := 0; i < 20 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
	})
	var port string
	for i := 0; i < 100 && port == ""; i++ {
		time.Sleep(100 * time.Millisecond)
		if raw, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			port = strings.Split(string(raw), "\n")[0]
		}
	}
	if port == "" {
		t.Fatal("Chrome did not start")
	}
	var list []struct{ Type, WebSocketDebuggerURL string }
	for i := 0; i < 50; i++ {
		resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err == nil {
			json.NewDecoder(resp.Body).Decode(&list)
			resp.Body.Close()
			if len(list) > 0 {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	url := ""
	for _, p := range list {
		if p.Type == "page" {
			url = p.WebSocketDebuggerURL
		}
	}
	if url == "" {
		t.Fatal("no page target")
	}
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(64 << 20)
	b.conn = conn
	go b.read()
	for _, m := range []string{"Page.enable", "Runtime.enable", "Log.enable"} {
		b.call(m, nil)
	}
	return b
}

func (b *browser) read() {
	for {
		_, msg, err := b.conn.ReadMessage()
		if err != nil {
			return
		}
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct{ Message string }
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		if m.ID != 0 {
			b.mu.Lock()
			ch := b.waits[m.ID]
			delete(b.waits, m.ID)
			b.mu.Unlock()
			if ch != nil {
				if m.Error != nil {
					ch <- json.RawMessage(`{"cdpError":` + fmt.Sprintf("%q", m.Error.Message) + `}`)
				} else {
					ch <- m.Result
				}
			}
			continue
		}
		switch m.Method {
		case "Runtime.exceptionThrown":
			var p struct {
				ExceptionDetails struct {
					Text      string
					Exception struct{ Description string }
				}
			}
			json.Unmarshal(m.Params, &p)
			b.addErr("exception: " + p.ExceptionDetails.Text + " " + p.ExceptionDetails.Exception.Description)
		case "Runtime.consoleAPICalled":
			var p struct {
				Type string
				Args []struct {
					Value       interface{}
					Description string
				}
			}
			json.Unmarshal(m.Params, &p)
			if p.Type == "error" {
				var parts []string
				for _, a := range p.Args {
					parts = append(parts, fmt.Sprint(a.Value, a.Description))
				}
				b.addErr("console.error: " + strings.Join(parts, " "))
			}
		case "Log.entryAdded":
			var p struct {
				Entry struct{ Level, Text, URL string }
			}
			json.Unmarshal(m.Params, &p)
			if p.Entry.Level == "error" {
				b.addErr("log: " + p.Entry.Text + " " + p.Entry.URL)
			}
		}
	}
}

func (b *browser) addErr(s string) { b.mu.Lock(); b.errs = append(b.errs, s); b.mu.Unlock() }

// takeErrors returns and clears the collected page errors. Errors the test expects (a refused
// purchase answers 402, and Chrome logs every failed fetch) can be filtered with ignore.
func (b *browser) takeErrors(ignore ...string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
next:
	for _, e := range b.errs {
		for _, ig := range ignore {
			if strings.Contains(e, ig) {
				continue next
			}
		}
		out = append(out, e)
	}
	b.errs = nil
	return out
}

func (b *browser) call(method string, params interface{}) json.RawMessage {
	b.t.Helper()
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	ch := make(chan json.RawMessage, 1)
	b.waits[id] = ch
	b.mu.Unlock()
	b.wmu.Lock()
	err := b.conn.WriteJSON(map[string]interface{}{"id": id, "method": method, "params": params})
	b.wmu.Unlock()
	if err != nil {
		b.t.Fatal(err)
	}
	select {
	case r := <-ch:
		if strings.HasPrefix(string(r), `{"cdpError"`) {
			b.t.Fatalf("%s: %s", method, r)
		}
		return r
	case <-time.After(30 * time.Second):
		b.t.Fatalf("%s: no answer", method)
	}
	return nil
}

// eval runs an expression (awaiting a promise) and returns its JSON value.
func (b *browser) eval(js string) json.RawMessage {
	b.t.Helper()
	r := b.call("Runtime.evaluate", map[string]interface{}{"expression": js, "awaitPromise": true, "returnByValue": true})
	var out struct {
		Result struct {
			Value json.RawMessage
		}
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	json.Unmarshal(r, &out)
	if out.ExceptionDetails != nil {
		b.t.Fatalf("eval %q: %s %s", js, out.ExceptionDetails.Text, out.ExceptionDetails.Exception.Description)
	}
	return out.Result.Value
}

func (b *browser) str(js string) string {
	var s string
	json.Unmarshal(b.eval(js), &s)
	return s
}

func (b *browser) truthy(js string) bool {
	var v interface{}
	json.Unmarshal(b.eval(js), &v)
	switch x := v.(type) {
	case bool:
		return x
	case nil:
		return false
	case string:
		return x != ""
	case float64:
		return x != 0
	}
	return true
}

func (b *browser) waitFor(what, js string) {
	b.t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if b.truthy(js) {
			return
		}
		time.Sleep(60 * time.Millisecond)
	}
	b.t.Fatalf("timed out waiting for %s\npage text: %.600s\nerrors: %v", what, b.str(`document.body.innerText`), b.errs)
}

func (b *browser) navigate(url string) {
	b.t.Helper()
	b.call("Page.navigate", map[string]string{"url": url})
}

func (b *browser) waitText(sub string) {
	b.t.Helper()
	b.waitFor("text "+sub, fmt.Sprintf(`document.body.innerText.includes(%q)`, sub))
}

func (b *browser) click(sel string) {
	b.t.Helper()
	b.waitFor("selector "+sel, fmt.Sprintf(`!!document.querySelector(%q)`, sel))
	b.eval(fmt.Sprintf(`document.querySelector(%q).click()`, sel))
}

// fill sets form fields by name inside the form matching sel and submits it the way a click on the
// submit button would (requestSubmit fires the submit event).
func (b *browser) fill(sel string, vals map[string]string, submit bool) {
	b.t.Helper()
	b.waitFor("form "+sel, fmt.Sprintf(`!!document.querySelector(%q)`, sel))
	for k, v := range vals {
		b.eval(fmt.Sprintf(`(() => { const f = document.querySelector(%q); const e = f.elements[%q]; if (!e) throw new Error('no field '+%q);
			if (e.type === 'checkbox') e.checked = %q === 'on'; else e.value = %q; })()`, sel, k, k, v, v))
	}
	if submit {
		b.eval(fmt.Sprintf(`document.querySelector(%q).requestSubmit()`, sel))
	}
}

func (b *browser) shot(name string) {
	b.t.Helper()
	dir := os.Getenv("RA_SCREENSHOTS")
	if dir == "" {
		return
	}
	os.MkdirAll(dir, 0o755)
	r := b.call("Page.captureScreenshot", map[string]interface{}{"format": "png"})
	var out struct{ Data []byte }
	json.Unmarshal(r, &out)
	if len(out.Data) == 0 {
		b.t.Fatal("empty screenshot")
	}
	os.WriteFile(filepath.Join(dir, name+".png"), out.Data, 0o644)
}

// setFile attaches a file to an <input type=file> the way the file picker would.
func (b *browser) setFile(sel, path string) {
	b.t.Helper()
	b.waitFor("file input "+sel, fmt.Sprintf(`!!document.querySelector(%q)`, sel))
	doc := b.call("DOM.getDocument", map[string]interface{}{"depth": 0})
	var d struct{ Root struct{ NodeID int } }
	json.Unmarshal(doc, &d)
	q := b.call("DOM.querySelector", map[string]interface{}{"nodeId": d.Root.NodeID, "selector": sel})
	var n struct{ NodeID int }
	json.Unmarshal(q, &n)
	if n.NodeID == 0 {
		b.t.Fatalf("no node for %s", sel)
	}
	b.call("DOM.setFileInputFiles", map[string]interface{}{"nodeId": n.NodeID, "files": []string{path}})
}
