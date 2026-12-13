package racore

import (
	"context"
	"errors"
	"io"

	"redx/box"
)

// Store is the narrow view of RedX that ra-core needs: whole-record reads and writes on RedX file
// types, plus packs. Whole-record writes are atomic in RedX, which is what ra-core relies on for
// multi-field updates (a team and its seats are one record).
//
// ra-core is the only writer of business data (SPEC §19, principle 1), and serializes its own
// read-modify-write cycles in-process. There is no cross-process locking: run exactly one ra-core
// per RedX database.
type Store interface {
	// Get returns the record body, or found=false.
	Get(ctx context.Context, file, boxName string, id int64) (body *box.Box, found bool, err error)
	// Put writes a whole record. ttl is required for *.red-xai-db-qs files and refused elsewhere.
	Put(ctx context.Context, file, boxName string, id int64, body *box.Box, ttl *TTL) error
	// Delete removes a record; deleting a missing record is not an error.
	Delete(ctx context.Context, file, boxName string, id int64) error
	// List returns every record of a box type. Every record ra-core writes has an "Id" field, which
	// List uses for the record id.
	List(ctx context.Context, file, boxName string) ([]Record, error)

	PackPut(ctx context.Context, pack, name string, r io.Reader, size int64, sha256hex string) error
	PackGet(ctx context.Context, pack, name string) (io.ReadCloser, error)
	PackDelete(ctx context.Context, pack, name string) error
}

// Record is one listed record.
type Record struct {
	ID   int64
	Body *box.Box
}

// TTL is a record lifetime in seconds. Sliding TTLs restart on every read.
type TTL struct {
	Seconds int
	Sliding bool
}

// Errors from stores.
var (
	ErrTTLRequired  = errors.New("a TTL is required for volatile (-qs) files")
	ErrTTLForbidden = errors.New("a TTL is not allowed on durable files")
	ErrStoreAuth    = errors.New("the RedX key was refused")
	ErrNoPack       = errors.New("pack file not found")
)

func isVolatile(file string) bool {
	return hasSuffix(file, ".red-xai-db-qs") || hasSuffix(file, ".red-xai-db-qs-ls")
}

func hasSuffix(s, suf string) bool { return len(s) >= len(suf) && s[len(s)-len(suf):] == suf }
