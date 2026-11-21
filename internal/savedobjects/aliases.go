package savedobjects

import (
	"encoding/json"

	bolt "go.etcd.io/bbolt"
)

const aliasBucket = "_aliases"

// AliasesAction is one entry in a POST /_aliases body.
type AliasesAction struct {
	Add    *AliasOp `json:"add,omitempty"`
	Remove *AliasOp `json:"remove,omitempty"`
}

type AliasOp struct {
	Index string `json:"index"`
	Alias string `json:"alias"`
}

func (s *Store) SetAlias(alias, index string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte(aliasBucket))
		if err != nil {
			return err
		}
		return b.Put([]byte(alias), []byte(index))
	})
}

func (s *Store) DeleteAlias(alias string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(aliasBucket))
		if b == nil {
			return nil
		}
		return b.Delete([]byte(alias))
	})
}

func (s *Store) Aliases() map[string]string {
	out := map[string]string{}
	_ = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(aliasBucket))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			out[string(k)] = string(v)
			return nil
		})
	})
	return out
}

func (s *Store) ApplyAliases(body json.RawMessage) error {
	var req struct {
		Actions []AliasesAction `json:"actions"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	for _, a := range req.Actions {
		if a.Add != nil {
			if err := s.SetAlias(a.Add.Alias, a.Add.Index); err != nil {
				return err
			}
		}
		if a.Remove != nil {
			if err := s.DeleteAlias(a.Remove.Alias); err != nil {
				return err
			}
		}
	}
	return nil
}
