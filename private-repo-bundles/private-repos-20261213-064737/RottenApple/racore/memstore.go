package racore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"redx/box"
)

// ErrInjected is returned by MemStore after FailWritesAfter is exhausted.
var ErrInjected = errors.New("injected store failure")

// MemStore is an in-process Store used by tests and by `ra-core --memory`. It keeps record bodies
// as Box text (the same text RedX stores), enforces the TTL rules of the real engines, and can
// inject write failures to test crash recovery. It is NOT durable.
type MemStore struct {
	mu    sync.Mutex
	Clock func() time.Time
	recs  map[string]*memRec
	packs map[string][]byte

	failAfter int // -1 = never
	writes    int
}

type memRec struct {
	text    string
	exp     time.Time // zero = none
	ttl     time.Duration
	sliding bool
}

// NewMemStore creates a store using clock (nil = time.Now).
func NewMemStore(clock func() time.Time) *MemStore {
	if clock == nil {
		clock = time.Now
	}
	return &MemStore{Clock: clock, recs: map[string]*memRec{}, packs: map[string][]byte{}, failAfter: -1}
}

// FailWritesAfter makes the n+1'th write (Put, Delete or PackPut) and every later one fail
// with ErrInjected. n < 0 disables injection. The counter restarts at 0.
func (m *MemStore) FailWritesAfter(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failAfter, m.writes = n, 0
}

func (m *MemStore) writeGate() error {
	if m.failAfter >= 0 {
		if m.writes >= m.failAfter {
			return ErrInjected
		}
		m.writes++
	}
	return nil
}

func memKey(file, boxName string, id int64) string { return fmt.Sprintf("%s|%s|%d", file, boxName, id) }

func (m *MemStore) live(k string, r *memRec) bool {
	if r.exp.IsZero() {
		return true
	}
	if !m.Clock().Before(r.exp) {
		delete(m.recs, k)
		return false
	}
	return true
}

func (m *MemStore) Get(_ context.Context, file, boxName string, id int64) (*box.Box, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memKey(file, boxName, id)
	r, ok := m.recs[k]
	if !ok || !m.live(k, r) {
		return nil, false, nil
	}
	if r.sliding {
		r.exp = m.Clock().Add(r.ttl)
	}
	v, err := box.ParseValue(r.text)
	if err != nil || v.Kind != box.KindBox {
		return nil, false, fmt.Errorf("memstore: corrupt record %s: %v", k, err)
	}
	return v.Box, true, nil
}

func (m *MemStore) Put(_ context.Context, file, boxName string, id int64, body *box.Box, ttl *TTL) error {
	if isVolatile(file) && ttl == nil {
		return ErrTTLRequired
	}
	if !isVolatile(file) && ttl != nil {
		return ErrTTLForbidden
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.writeGate(); err != nil {
		return err
	}
	r := &memRec{text: box.BoxValue(body).String()}
	if ttl != nil {
		if ttl.Seconds <= 0 {
			return errors.New("memstore: ttl must be positive")
		}
		r.ttl = time.Duration(ttl.Seconds) * time.Second
		r.sliding = ttl.Sliding
		r.exp = m.Clock().Add(r.ttl)
	}
	m.recs[memKey(file, boxName, id)] = r
	return nil
}

func (m *MemStore) Delete(_ context.Context, file, boxName string, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.writeGate(); err != nil {
		return err
	}
	delete(m.recs, memKey(file, boxName, id))
	return nil
}

func (m *MemStore) List(_ context.Context, file, boxName string) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := file + "|" + boxName + "|"
	var keys []string
	for k := range m.recs {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []Record
	for _, k := range keys {
		r := m.recs[k]
		if !m.live(k, r) {
			continue
		}
		v, err := box.ParseValue(r.text)
		if err != nil || v.Kind != box.KindBox {
			return nil, fmt.Errorf("memstore: corrupt record %s", k)
		}
		var id int64
		if e := v.Box.Get("Id", 0, false); e != nil {
			if f, ok := e.Value.Float(); ok {
				id = int64(f)
			}
		}
		out = append(out, Record{ID: id, Body: v.Box})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemStore) PackPut(_ context.Context, pack, name string, r io.Reader, _ int64, want string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if want != "" {
		s := sha256.Sum256(data)
		if hex.EncodeToString(s[:]) != strings.ToLower(want) {
			return errors.New("memstore: pack checksum mismatch")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.writeGate(); err != nil {
		return err
	}
	m.packs[pack+"/"+name] = data
	return nil
}

func (m *MemStore) PackGet(_ context.Context, pack, name string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.packs[pack+"/"+name]
	if !ok {
		return nil, ErrNoPack
	}
	return io.NopCloser(bytes.NewReader(d)), nil
}

func (m *MemStore) PackDelete(_ context.Context, pack, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.writeGate(); err != nil {
		return err
	}
	delete(m.packs, pack+"/"+name)
	return nil
}

// PackNames lists stored pack files (tests).
func (m *MemStore) PackNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for k := range m.packs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Dump returns the Box text of a record (tests: "no secrets in storage" checks).
func (m *MemStore) Dump() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, r := range m.recs {
		out[k] = r.text
	}
	return out
}
