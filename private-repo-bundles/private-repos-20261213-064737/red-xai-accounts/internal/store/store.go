// Package store is the storage seam. Production uses RedX (RedXStore); tests and --dev use MemStore.
//
// Records are JSON-compatible maps (string, float64, bool, []any, map[string]any) addressed by kind and a
// string key. Every record carries its own "key" field. Writes are whole-record. The accounts service
// serializes its own read-modify-write cycles in-process: run exactly one service process per database.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Store is the narrow storage interface the service needs.
type Store interface {
	Get(ctx context.Context, kind, key string) (map[string]any, bool, error)
	Put(ctx context.Context, kind, key string, rec map[string]any) error
	Delete(ctx context.Context, kind, key string) error
	List(ctx context.Context, kind string) ([]map[string]any, error)
}

// ErrCollision is returned when two keys map to the same backend id (RedX ids are hashes of keys).
var ErrCollision = errors.New("store: key collision")

// ToMap converts a JSON-tagged struct to a record map.
func ToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(b, &m)
}

// FromMap fills a JSON-tagged struct from a record map.
func FromMap(m map[string]any, out any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// GetAs reads a record into out.
func GetAs(ctx context.Context, s Store, kind, key string, out any) (bool, error) {
	m, ok, err := s.Get(ctx, kind, key)
	if err != nil || !ok {
		return false, err
	}
	return true, FromMap(m, out)
}

// PutAs writes a struct, setting its "key" field.
func PutAs(ctx context.Context, s Store, kind, key string, v any) error {
	m, err := ToMap(v)
	if err != nil {
		return err
	}
	m["key"] = key
	return s.Put(ctx, kind, key, m)
}

// MemStore is the in-memory backend (tests and --dev only).
type MemStore struct {
	mu   sync.RWMutex
	data map[string]map[string][]byte
}

// NewMem returns an empty in-memory store.
func NewMem() *MemStore { return &MemStore{data: map[string]map[string][]byte{}} }

func (m *MemStore) Get(_ context.Context, kind, key string) (map[string]any, bool, error) {
	m.mu.RLock()
	b, ok := m.data[kind][key]
	m.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	var r map[string]any
	return r, true, json.Unmarshal(b, &r)
}

func (m *MemStore) Put(_ context.Context, kind, key string, rec map[string]any) error {
	rec["key"] = key
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data[kind] == nil {
		m.data[kind] = map[string][]byte{}
	}
	m.data[kind][key] = b
	return nil
}

func (m *MemStore) Delete(_ context.Context, kind, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data[kind], key)
	return nil
}

func (m *MemStore) List(_ context.Context, kind string) ([]map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	keys := make([]string, 0, len(m.data[kind]))
	for k := range m.data[kind] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		var r map[string]any
		if err := json.Unmarshal(m.data[kind][k], &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// MustJSON renders a record (tests and debugging).
func MustJSON(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}
