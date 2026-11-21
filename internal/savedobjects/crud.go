package savedobjects

import (
	"encoding/json"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

func (s *Store) Get(index, id string) (*Record, error) {
	var rec *Record
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(index))
		if b == nil {
			return ErrNotFound
		}
		v := b.Get([]byte(id))
		if v == nil {
			return ErrNotFound
		}
		var r Record
		if err := json.Unmarshal(v, &r); err != nil {
			return fmt.Errorf("unmarshal record: %w", err)
		}
		rec = &r
		return nil
	})
	return rec, err
}

func (s *Store) Put(index, id string, source json.RawMessage) (*Record, error) {
	var rec *Record
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte(index))
		if err != nil {
			return err
		}
		prev := loadPrev(b, id)
		r, err := writeRecord(b, id, source, prev)
		if err != nil {
			return err
		}
		rec = r
		return nil
	})
	return rec, err
}

func (s *Store) Delete(index, id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(index))
		if b == nil {
			return ErrNotFound
		}
		return b.Delete([]byte(id))
	})
}

func (s *Store) Update(index, id string, partial json.RawMessage) (*Record, error) {
	var rec *Record
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(index))
		if b == nil {
			return ErrNotFound
		}
		v := b.Get([]byte(id))
		if v == nil {
			return ErrNotFound
		}
		var prev Record
		if err := json.Unmarshal(v, &prev); err != nil {
			return err
		}
		merged, err := mergeJSON(prev.Source, partial)
		if err != nil {
			return err
		}
		r, err := writeRecord(b, id, merged, prev)
		if err != nil {
			return err
		}
		rec = r
		return nil
	})
	return rec, err
}

// loadPrev returns the existing record for id (zero-valued Record if absent or
// corrupt). The zero Record means a new document will start at version 1.
func loadPrev(b *bolt.Bucket, id string) Record {
	v := b.Get([]byte(id))
	if v == nil {
		return Record{}
	}
	var prev Record
	_ = json.Unmarshal(v, &prev)
	return prev
}

// writeRecord persists a new Record built by bumping prev's counters.
// Record serialization cannot realistically fail, so json.Marshal error is dropped.
func writeRecord(b *bolt.Bucket, id string, source json.RawMessage, prev Record) (*Record, error) {
	r := Record{
		ID:          id,
		Source:      source,
		Version:     prev.Version + 1,
		SeqNo:       prev.SeqNo + 1,
		PrimaryTerm: prev.PrimaryTerm + 1,
	}
	blob, _ := json.Marshal(r)
	if err := b.Put([]byte(id), blob); err != nil {
		return nil, err
	}
	return &r, nil
}

func mergeJSON(orig, patch json.RawMessage) (json.RawMessage, error) {
	var base, overlay map[string]any
	if err := json.Unmarshal(orig, &base); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(patch, &overlay); err != nil {
		return nil, err
	}
	// ES _update accepts either {"doc": {...}} or a bare object.
	if doc, ok := overlay["doc"].(map[string]any); ok {
		overlay = doc
	}
	deepMerge(base, overlay)
	return json.Marshal(base)
}

// deepMerge recursively merges src into dst: nested objects are merged rather
// than replaced, so a partial update (e.g. task.status) preserves sibling fields.
func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}
