package savedobjects

import (
	"encoding/json"
	"errors"
)

// ErrNotFound is returned when a document or index is missing.
var ErrNotFound = errors.New("not found")

// Record is the versioned envelope stored per document.
type Record struct {
	ID          string          `json:"_id"`
	Source      json.RawMessage `json:"_source"`
	Version     int64           `json:"_version"`
	SeqNo       int64           `json:"_seq_no"`
	PrimaryTerm int64           `json:"_primary_term"`
}

// Store is the saved-object store over a pluggable storage engine.
// Each ES index maps to a bucket; key = document _id, value = JSON Record.
type Store struct {
	engine Engine
}

// Open backs the store with a BoltDB file at path.
func Open(path string) (*Store, error) {
	e, err := newBoltEngine(path)
	if err != nil {
		return nil, err
	}
	return &Store{engine: e}, nil
}

// NewWithEngine backs the store with any Engine (memory, etcd, ...).
func NewWithEngine(e Engine) *Store { return &Store{engine: e} }

func (s *Store) Close() error { return s.engine.Close() }

func (s *Store) CreateIndex(name string) error {
	return s.engine.Update(func(tx Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(name))
		return err
	})
}

func (s *Store) IndexExists(name string) bool {
	var exists bool
	_ = s.engine.View(func(tx Tx) error {
		exists = tx.Bucket([]byte(name)) != nil
		return nil
	})
	return exists
}

func (s *Store) DeleteIndex(name string) error {
	return s.engine.Update(func(tx Tx) error {
		return tx.DeleteBucket([]byte(name))
	})
}

func (s *Store) Indices() []string {
	var out []string
	_ = s.engine.View(func(tx Tx) error {
		return tx.ForEachBucket(func(name []byte) error {
			if !reservedBuckets[string(name)] {
				out = append(out, string(name))
			}
			return nil
		})
	})
	return out
}
