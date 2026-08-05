package savedobjects

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// engineContract exercises the Engine semantics every backend must satisfy.
func engineContract(t *testing.T, e Engine) {
	t.Helper()

	// Buckets are created idempotently and become visible.
	err := e.Update(func(tx Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("idx"))
		if err != nil {
			return err
		}
		if err := b.Put([]byte("k2"), []byte("v2")); err != nil {
			return err
		}
		return b.Put([]byte("k1"), []byte("v1"))
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	err = e.View(func(tx Tx) error {
		b := tx.Bucket([]byte("idx"))
		if b == nil {
			t.Fatal("bucket idx missing after create")
		}
		if got := string(b.Get([]byte("k1"))); got != "v1" {
			t.Errorf("Get(k1) = %q, want v1", got)
		}
		if b.Get([]byte("absent")) != nil {
			t.Error("Get(absent) must be nil")
		}
		var keys []string
		_ = b.ForEach(func(k, v []byte) error {
			keys = append(keys, string(k))
			return nil
		})
		if len(keys) != 2 || keys[0] != "k1" || keys[1] != "k2" {
			t.Errorf("ForEach keys = %v, want sorted [k1 k2]", keys)
		}
		if tx.Bucket([]byte("nope")) != nil {
			t.Error("missing bucket must be nil")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("View: %v", err)
	}

	// Delete a key, enumerate buckets, drop the bucket.
	err = e.Update(func(tx Tx) error {
		b := tx.Bucket([]byte("idx"))
		if err := b.Delete([]byte("k1")); err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists([]byte("aaa")); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	var buckets []string
	_ = e.View(func(tx Tx) error {
		return tx.ForEachBucket(func(name []byte) error {
			buckets = append(buckets, string(name))
			return nil
		})
	})
	if len(buckets) != 2 || buckets[0] != "aaa" || buckets[1] != "idx" {
		t.Errorf("buckets = %v, want sorted [aaa idx]", buckets)
	}

	err = e.Update(func(tx Tx) error { return tx.DeleteBucket([]byte("idx")) })
	if err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	_ = e.View(func(tx Tx) error {
		if tx.Bucket([]byte("idx")) != nil {
			t.Error("bucket idx still visible after delete")
		}
		return nil
	})
	if err := e.Update(func(tx Tx) error { return tx.DeleteBucket([]byte("idx")) }); err == nil {
		t.Error("deleting a missing bucket must error (bolt semantics)")
	}
}

func TestBoltEngineContract(t *testing.T) {
	e, err := newBoltEngine(filepath.Join(t.TempDir(), "contract.db"))
	if err != nil {
		t.Fatalf("newBoltEngine: %v", err)
	}
	t.Cleanup(func() { e.Close() })
	engineContract(t, e)
}

func TestMemoryEngineContract(t *testing.T) {
	engineContract(t, NewMemoryEngine())
}

func TestStoreOverMemoryEngine(t *testing.T) {
	s := NewWithEngine(NewMemoryEngine())
	t.Cleanup(func() { s.Close() })

	if err := s.CreateIndex(".kibana"); err != nil {
		t.Fatalf("CreateIndex: %v", err)
	}
	if _, err := s.Put(".kibana", "d1", json.RawMessage(`{"title":"t"}`)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rec, err := s.Get(".kibana", "d1")
	if err != nil || rec.Version != 1 {
		t.Fatalf("Get = %+v, %v; want version 1", rec, err)
	}
	if _, err := s.Put(".kibana", "d1", json.RawMessage(`{"title":"t2"}`)); err != nil {
		t.Fatalf("Put 2: %v", err)
	}
	rec, _ = s.Get(".kibana", "d1")
	if rec.Version != 2 {
		t.Errorf("version after update = %d, want 2", rec.Version)
	}
	if got := s.Indices(); len(got) != 1 || got[0] != ".kibana" {
		t.Errorf("Indices = %v, want [.kibana]", got)
	}
}

func TestBackupUnsupportedOnMemoryEngine(t *testing.T) {
	s := NewWithEngine(NewMemoryEngine())
	t.Cleanup(func() { s.Close() })

	h := BackupHandler(s)
	reqRec := doBackupRequest(t, h)
	if reqRec.Code != 501 {
		t.Fatalf("status = %d, want 501 for non-snapshot engine", reqRec.Code)
	}
}

// --- etcd engine ---

// fakeKV is a map-backed clientv3.KV good enough for the engine: it honors
// exact keys and WithPrefix ranges and returns keys in sorted order.
type fakeKV struct {
	mu      sync.Mutex
	data    map[string]string
	failing bool
}

func newFakeKV() *fakeKV { return &fakeKV{data: map[string]string{}} }

var errEtcdDown = errors.New("etcd down")

func (f *fakeKV) rangeKeys(key, end string) []string {
	keys := make([]string, 0, len(f.data))
	for k := range f.data {
		if end == "" {
			if k == key {
				keys = append(keys, k)
			}
		} else if k >= key && k < end {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeKV) Get(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	if f.failing {
		return nil, errEtcdDown
	}
	op := clientv3.OpGet(key, opts...)
	f.mu.Lock()
	defer f.mu.Unlock()
	var kvs []*mvccpb.KeyValue
	for _, k := range f.rangeKeys(key, string(op.RangeBytes())) {
		kvs = append(kvs, &mvccpb.KeyValue{Key: []byte(k), Value: []byte(f.data[k])})
	}
	return &clientv3.GetResponse{Kvs: kvs, Count: int64(len(kvs))}, nil
}

func (f *fakeKV) Put(_ context.Context, key, val string, _ ...clientv3.OpOption) (*clientv3.PutResponse, error) {
	if f.failing {
		return nil, errEtcdDown
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[key] = val
	return &clientv3.PutResponse{}, nil
}

func (f *fakeKV) Delete(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	if f.failing {
		return nil, errEtcdDown
	}
	op := clientv3.OpDelete(key, opts...)
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := f.rangeKeys(key, string(op.RangeBytes()))
	for _, k := range keys {
		delete(f.data, k)
	}
	return &clientv3.DeleteResponse{Deleted: int64(len(keys))}, nil
}

func TestEtcdEngineContract(t *testing.T) {
	engineContract(t, NewEtcdEngine(newFakeKV(), nil))
}

func TestEtcdEngineSurfacesBackendErrors(t *testing.T) {
	kv := newFakeKV()
	kv.failing = true
	e := NewEtcdEngine(kv, nil)

	if err := e.View(func(Tx) error { return nil }); err == nil {
		t.Fatal("View must surface etcd errors")
	}
	err := e.Update(func(tx Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte("x"))
		return err
	})
	if err == nil {
		t.Fatal("Update must surface etcd errors")
	}
}

func TestStoreOverEtcdEngine(t *testing.T) {
	s := NewWithEngine(NewEtcdEngine(newFakeKV(), nil))
	t.Cleanup(func() { s.Close() })

	if err := s.CreateIndex(".kibana"); err != nil {
		t.Fatalf("CreateIndex: %v", err)
	}
	if _, err := s.Put(".kibana", "d1", json.RawMessage(`{"title":"a"}`)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rec, err := s.Get(".kibana", "d1")
	if err != nil || rec.Version != 1 {
		t.Fatalf("Get = %+v, %v; want version 1", rec, err)
	}

	if err := s.CloneIndex(".kibana", ".kibana_2"); err != nil {
		t.Fatalf("CloneIndex: %v", err)
	}
	if _, err := s.Get(".kibana_2", "d1"); err != nil {
		t.Fatalf("Get from clone: %v", err)
	}

	n, err := s.CopyDocs(".kibana", ".kibana_3")
	if err != nil || n != 1 {
		t.Fatalf("CopyDocs = %d, %v; want 1 copied", n, err)
	}

	if err := s.SetAlias(".kibana_current", ".kibana_2"); err != nil {
		t.Fatalf("SetAlias: %v", err)
	}
	if got := s.ResolveIndex(".kibana_current"); got != ".kibana_2" {
		t.Errorf("ResolveIndex = %q, want .kibana_2", got)
	}

	indices := s.Indices()
	if len(indices) != 3 {
		t.Errorf("Indices = %v, want 3 concrete indices", indices)
	}
}
