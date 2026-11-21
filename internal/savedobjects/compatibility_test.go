package savedobjects

import (
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestOpenLegacyDatabase(t *testing.T) {
	const index = ".kibana_8.17.0_001"
	const source = `{"type":"dashboard","title":"Example"}`
	const mapping = `{"properties":{"title":{"type":"text"}}}`
	path := filepath.Join(t.TempDir(), "savedobjects.db")

	// Seed the historical on-disk representation independently of the store.
	db, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, entry := range []struct{ bucket, key, value string }{
			{index, "dashboard:1", `{"_id":"dashboard:1","_source":` + source + `,"_version":3,"_seq_no":5,"_primary_term":2}`},
			{"_aliases", ".kibana", index},
			{"_index_meta", index, `{"mappings":` + mapping + `}`},
		} {
			bucket, err := tx.CreateBucket([]byte(entry.bucket))
			if err != nil {
				return err
			}
			if err := bucket.Put([]byte(entry.key), []byte(entry.value)); err != nil {
				return err
			}
		}
		return nil
	})
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	target := s.ResolveIndex(".kibana")
	if target != index || string(s.IndexMeta(target).Mappings) != mapping {
		t.Fatalf("unexpected index metadata for alias .kibana: %q, %+v", target, s.IndexMeta(target))
	}
	rec, err := s.Get(target, "dashboard:1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ID != "dashboard:1" || string(rec.Source) != source || rec.Version != 3 || rec.SeqNo != 5 || rec.PrimaryTerm != 2 {
		t.Fatalf("unexpected record %+v", rec)
	}
}
