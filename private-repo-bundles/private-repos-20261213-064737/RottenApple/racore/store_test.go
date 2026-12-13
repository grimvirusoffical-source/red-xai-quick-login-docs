package racore

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"redx/box"
)

func mkBox(t *testing.T, kv map[string]string) *box.Box {
	t.Helper()
	b, err := Encode(&Counter{ID: 7, Key: kv["Key"], Next: 42})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// storeConformance is run against MemStore and against a real redxd so the fake cannot drift.
// wait sleeps (real time for redxd, fake-clock advance for MemStore).
func storeConformance(t *testing.T, st Store, wait func(time.Duration)) {
	ctx := context.Background()
	const f = "conf.red-xai.db"

	// record round trip, overwrite, list, delete
	b := mkBox(t, map[string]string{"Key": "one"})
	b.Put(box.NewEntry("Id", nil, box.Int(7)))
	if err := st.Put(ctx, f, "Counter", 7, b, nil); err != nil {
		t.Fatalf("put: %v", err)
	}
	got, ok, err := st.Get(ctx, f, "Counter", 7)
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	var c Counter
	if err := DecodeRecord(7, got, &c); err != nil || c.Key != "one" || c.Next != 42 {
		t.Fatalf("decode: %+v %v", c, err)
	}
	if _, ok, err := st.Get(ctx, f, "Counter", 8); err != nil || ok {
		t.Fatalf("missing record: ok=%v err=%v", ok, err)
	}
	// special characters in values survive
	nasty := "quote\" bracket[ID=1] newline\n unicode é 漢 backslash\\ semicolon; at@ star*"
	b2, _ := Encode(&Counter{ID: 9, Key: nasty, Next: 1 << 40})
	b2.Put(box.NewEntry("Id", nil, box.Int(9)))
	if err := st.Put(ctx, f, "Counter", 9, b2, nil); err != nil {
		t.Fatalf("put nasty: %v", err)
	}
	got, ok, err = st.Get(ctx, f, "Counter", 9)
	if err != nil || !ok {
		t.Fatalf("get nasty: %v %v", ok, err)
	}
	var c2 Counter
	if err := DecodeRecord(9, got, &c2); err != nil || c2.Key != nasty || c2.Next != 1<<40 {
		t.Fatalf("nasty round trip: %+v %v", c2, err)
	}
	// overwrite is whole-record
	b3, _ := Encode(&Counter{ID: 7, Key: "two", Next: 1})
	b3.Put(box.NewEntry("Id", nil, box.Int(7)))
	if err := st.Put(ctx, f, "Counter", 7, b3, nil); err != nil {
		t.Fatal(err)
	}
	got, _, _ = st.Get(ctx, f, "Counter", 7)
	var c3 Counter
	DecodeRecord(7, got, &c3)
	if c3.Key != "two" || c3.Next != 1 {
		t.Fatalf("overwrite: %+v", c3)
	}
	recs, err := st.List(ctx, f, "Counter")
	if err != nil || len(recs) != 2 {
		t.Fatalf("list: %d %v", len(recs), err)
	}
	seen := map[int64]string{}
	for _, r := range recs {
		var x Counter
		DecodeRecord(r.ID, r.Body, &x)
		seen[r.ID] = x.Key
	}
	if seen[7] != "two" || seen[9] != nasty {
		t.Fatalf("list content: %v", seen)
	}
	if err := st.Delete(ctx, f, "Counter", 7); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, f, "Counter", 7); err != nil {
		t.Fatalf("deleting a missing record must not error: %v", err)
	}
	if _, ok, _ := st.Get(ctx, f, "Counter", 7); ok {
		t.Fatal("still there after delete")
	}
	if recs, _ := st.List(ctx, f, "Counter"); len(recs) != 1 {
		t.Fatalf("list after delete: %d", len(recs))
	}
	// listing a box type with no records is empty, not an error
	if recs, err := st.List(ctx, f, "NoSuchBox"); err != nil || len(recs) != 0 {
		t.Fatalf("empty list: %d %v", len(recs), err)
	}
	if recs, err := st.List(ctx, "never-written.red-xai.db", "Counter"); err != nil || len(recs) != 0 {
		t.Fatalf("list of unwritten file: %d %v", len(recs), err)
	}
	// big ids (52-bit hid) are exact
	big := hid("some key")
	b4, _ := Encode(&Counter{ID: big, Key: "big", Next: 1})
	b4.Put(box.NewEntry("Id", nil, box.Int(big)))
	if err := st.Put(ctx, f, "Counter", big, b4, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.Get(ctx, f, "Counter", big); err != nil || !ok {
		t.Fatalf("big id: %v %v", ok, err)
	}
	found := false
	recs, _ = st.List(ctx, f, "Counter")
	for _, r := range recs {
		if r.ID == big {
			found = true
		}
	}
	if !found {
		t.Fatal("big id lost its value through List")
	}

	// volatile files: TTL required, fixed and sliding expiry
	const q = "conf.red-xai-db-qs"
	if err := st.Put(ctx, q, "S", 1, b, nil); err != ErrTTLRequired {
		t.Fatalf("volatile put without ttl: %v", err)
	}
	if err := st.Put(ctx, f, "Counter", 5, b, &TTL{Seconds: 5}); err != ErrTTLForbidden {
		t.Fatalf("durable put with ttl: %v", err)
	}
	if err := st.Put(ctx, q, "S", 1, b, &TTL{Seconds: 2}); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(ctx, q, "S", 2, b, &TTL{Seconds: 2, Sliding: true}); err != nil {
		t.Fatal(err)
	}
	wait(1200 * time.Millisecond)
	if _, ok, _ := st.Get(ctx, q, "S", 1); !ok {
		t.Fatal("fixed ttl expired early")
	}
	if _, ok, _ := st.Get(ctx, q, "S", 2); !ok { // this read restarts the sliding timer
		t.Fatal("sliding ttl expired early")
	}
	wait(1200 * time.Millisecond)
	if _, ok, _ := st.Get(ctx, q, "S", 1); ok {
		t.Fatal("fixed ttl did not expire")
	}
	if _, ok, _ := st.Get(ctx, q, "S", 2); !ok {
		t.Fatal("sliding ttl was not extended by the read")
	}
	wait(2500 * time.Millisecond)
	if _, ok, _ := st.Get(ctx, q, "S", 2); ok {
		t.Fatal("sliding ttl never expired")
	}

	// packs
	data := bytes.Repeat([]byte("pack-data-"), 300000) // 3 MB: several 1 MiB chunks
	sum := shaHex(data)
	if err := st.PackPut(ctx, "conf", "dir/a.bin", bytes.NewReader(data), int64(len(data)), sum); err != nil {
		t.Fatalf("pack put: %v", err)
	}
	rc, err := st.PackGet(ctx, "conf", "dir/a.bin")
	if err != nil {
		t.Fatalf("pack get: %v", err)
	}
	back, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(back, data) {
		t.Fatal("pack bytes differ")
	}
	if err := st.PackPut(ctx, "conf", "bad.bin", bytes.NewReader(data), int64(len(data)), strings.Repeat("0", 64)); err == nil {
		t.Fatal("pack put with wrong sha256 succeeded")
	}
	if rc, err := st.PackGet(ctx, "conf", "bad.bin"); err == nil {
		rc.Close()
		t.Fatal("a pack file with a wrong checksum was stored")
	}
	if _, err := st.PackGet(ctx, "conf", "nope.bin"); err != ErrNoPack {
		t.Fatalf("missing pack file: %v", err)
	}
	if err := st.PackDelete(ctx, "conf", "dir/a.bin"); err != nil {
		t.Fatal(err)
	}
	if err := st.PackDelete(ctx, "conf", "dir/a.bin"); err != nil {
		t.Fatalf("delete of a missing pack file: %v", err)
	}
	if _, err := st.PackGet(ctx, "conf", "dir/a.bin"); err != ErrNoPack {
		t.Fatalf("after delete: %v", err)
	}
}

func TestMemStoreConformance(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)}
	storeConformance(t, NewMemStore(clk.Now), clk.Advance)
}
