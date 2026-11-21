package savedobjects

import (
	"encoding/json"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// metaBucket stores per-index mappings/settings written by index-admin calls.
// reservedBuckets are internal buckets that are not real saved-object indices.
const metaBucket = "_index_meta"

var reservedBuckets = map[string]bool{aliasBucket: true, metaBucket: true}

// IndexMeta stores the declaration of an index and its original ES metadata.
type IndexMeta struct {
	Mappings json.RawMessage `json:"mappings,omitempty"`
	Settings json.RawMessage `json:"settings,omitempty"`
	Declared bool            `json:"declared,omitempty"`
}

// SetIndexMeta persists mappings/settings for index, preserving any field left nil.
func (s *Store) SetIndexMeta(index string, m IndexMeta) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte(metaBucket))
		if err != nil {
			return err
		}
		cur := readMeta(b, index)
		cur.Declared = cur.Declared || m.Declared
		if len(m.Mappings) > 0 {
			cur.Mappings = m.Mappings
		}
		if len(m.Settings) > 0 {
			cur.Settings = m.Settings
		}
		blob, _ := json.Marshal(cur)
		return b.Put([]byte(index), blob)
	})
}

// IndexMeta returns the stored metadata for index (zero value when absent).
func (s *Store) IndexMeta(index string) IndexMeta {
	var m IndexMeta
	_ = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(metaBucket))
		if b == nil {
			return nil
		}
		m = readMeta(b, index)
		return nil
	})
	return m
}

// IndexMappings returns a snapshot of the stored index mapping declarations.
func (s *Store) IndexMappings() map[string]json.RawMessage {
	mappings := make(map[string]json.RawMessage)
	_ = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(metaBucket))
		if b == nil {
			return nil
		}
		return b.ForEach(func(key, value []byte) error {
			var meta IndexMeta
			if json.Unmarshal(value, &meta) == nil && len(meta.Mappings) != 0 {
				mappings[string(key)] = meta.Mappings
			}
			return nil
		})
	})
	return mappings
}

func readMeta(b *bolt.Bucket, index string) IndexMeta {
	var m IndexMeta
	if v := b.Get([]byte(index)); v != nil {
		_ = json.Unmarshal(v, &m)
	}
	return m
}

// ResolveIndex maps an alias to its concrete index, or returns name unchanged.
func (s *Store) ResolveIndex(name string) string {
	if target, ok := s.Aliases()[name]; ok {
		return target
	}
	return name
}

// AliasesOf returns the aliases that point at the given concrete index.
func (s *Store) AliasesOf(index string) []string {
	var out []string
	for alias, target := range s.Aliases() {
		if target == index {
			out = append(out, alias)
		}
	}
	return out
}

// CloneIndex copies all documents from src into a new dst bucket (migration's
// CLONE_TEMP_TO_TARGET). A missing/empty src yields an empty dst.
func (s *Store) CloneIndex(src, dst string) error {
	if err := s.db.Update(func(tx *bolt.Tx) error {
		db, err := tx.CreateBucketIfNotExists([]byte(dst))
		if err != nil {
			return err
		}
		sb := tx.Bucket([]byte(src))
		if sb == nil {
			return nil
		}
		return sb.ForEach(func(k, v []byte) error { return db.Put(k, v) })
	}); err != nil {
		return err
	}
	return s.SetIndexMeta(dst, s.IndexMeta(src))
}

// CopyDocs copies documents from src into dst (migration's reindex), returning
// the number copied. dst is created if absent; a missing src copies nothing.
func (s *Store) CopyDocs(src, dst string) (int, error) {
	n := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		sb := tx.Bucket([]byte(src))
		if sb == nil {
			return nil
		}
		db, err := tx.CreateBucketIfNotExists([]byte(dst))
		if err != nil {
			return err
		}
		return sb.ForEach(func(k, v []byte) error {
			n++
			return db.Put(k, v)
		})
	})
	return n, err
}

// MatchIndices resolves a comma-separated list of index/alias names to the set
// of concrete, existing indices they reference (deduplicated, order-stable).
func (s *Store) MatchIndices(list string) []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		concrete := s.ResolveIndex(name)
		if reservedBuckets[concrete] || seen[concrete] || !s.IndexExists(concrete) {
			continue
		}
		seen[concrete] = true
		out = append(out, concrete)
	}
	return out
}
