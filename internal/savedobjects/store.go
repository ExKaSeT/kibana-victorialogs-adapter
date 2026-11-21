package savedobjects

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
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

// Store keeps one bbolt bucket per saved-object index. Document IDs are
// bucket keys and values are JSON-encoded Records.
type Store struct {
	db *bolt.DB
}

// Open backs the store with a BoltDB file at path.
func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open saved-object database: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) CreateIndex(name string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(name))
		return err
	})
}

func (s *Store) IndexExists(name string) bool {
	var exists bool
	_ = s.db.View(func(tx *bolt.Tx) error {
		exists = tx.Bucket([]byte(name)) != nil
		return nil
	})
	return exists
}

func (s *Store) DeleteIndex(name string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.DeleteBucket([]byte(name))
	})
}

func (s *Store) Indices() []string {
	var out []string
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.ForEach(func(name []byte, _ *bolt.Bucket) error {
			if !reservedBuckets[string(name)] {
				out = append(out, string(name))
			}
			return nil
		})
	})
	return out
}
