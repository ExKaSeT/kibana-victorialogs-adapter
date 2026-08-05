package savedobjects

import (
	"errors"
	"io"
)

// ErrSnapshotUnsupported is returned by Store.Snapshot when the configured
// storage engine has no consistent-snapshot capability (memory, etcd).
var ErrSnapshotUnsupported = errors.New("snapshot unsupported by storage backend")

// Engine is the key-value seam beneath the saved-object store. It mirrors
// bbolt's shape (named buckets of sorted key/value pairs, closure-scoped
// transactions) so the store logic stays engine-agnostic.
type Engine interface {
	View(fn func(Tx) error) error
	Update(fn func(Tx) error) error
	Close() error
}

// Tx is one transaction. Update transactions may create/delete buckets and
// write; View transactions must not mutate.
type Tx interface {
	// Bucket returns the named bucket, or nil when absent.
	Bucket(name []byte) Bucket
	CreateBucketIfNotExists(name []byte) (Bucket, error)
	// DeleteBucket errors when the bucket does not exist (bolt semantics).
	DeleteBucket(name []byte) error
	// ForEachBucket visits bucket names in lexical order.
	ForEachBucket(fn func(name []byte) error) error
}

// Bucket is a sorted key/value namespace.
type Bucket interface {
	// Get returns nil when the key is absent. The returned slice is only
	// valid inside the transaction.
	Get(key []byte) []byte
	Put(key, val []byte) error
	Delete(key []byte) error
	// ForEach visits keys in lexical order.
	ForEach(fn func(k, v []byte) error) error
}

// Snapshotter is implemented by engines that can stream a consistent,
// restorable copy of their whole dataset.
type Snapshotter interface {
	Snapshot(w io.Writer) (int64, error)
}
