package savedobjects

import (
	"errors"
	"sort"
	"sync"
)

var errBucketNotFound = errors.New("bucket not found")

// memoryEngine is a mutex-guarded in-memory Engine: the default for tests and
// available as the "memory" store backend for ephemeral deployments.
type memoryEngine struct {
	mu      sync.RWMutex
	buckets map[string]map[string][]byte
}

func NewMemoryEngine() Engine {
	return &memoryEngine{buckets: map[string]map[string][]byte{}}
}

func (e *memoryEngine) View(fn func(Tx) error) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return fn(memoryTx{engine: e})
}

func (e *memoryEngine) Update(fn func(Tx) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return fn(memoryTx{engine: e})
}

func (e *memoryEngine) Close() error { return nil }

type memoryTx struct {
	engine *memoryEngine
}

func (t memoryTx) Bucket(name []byte) Bucket {
	if _, ok := t.engine.buckets[string(name)]; !ok {
		return nil
	}
	return memoryBucket{engine: t.engine, name: string(name)}
}

func (t memoryTx) CreateBucketIfNotExists(name []byte) (Bucket, error) {
	if _, ok := t.engine.buckets[string(name)]; !ok {
		t.engine.buckets[string(name)] = map[string][]byte{}
	}
	return memoryBucket{engine: t.engine, name: string(name)}, nil
}

func (t memoryTx) DeleteBucket(name []byte) error {
	if _, ok := t.engine.buckets[string(name)]; !ok {
		return errBucketNotFound
	}
	delete(t.engine.buckets, string(name))
	return nil
}

func (t memoryTx) ForEachBucket(fn func(name []byte) error) error {
	names := make([]string, 0, len(t.engine.buckets))
	for name := range t.engine.buckets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := fn([]byte(name)); err != nil {
			return err
		}
	}
	return nil
}

type memoryBucket struct {
	engine *memoryEngine
	name   string
}

func (b memoryBucket) data() map[string][]byte { return b.engine.buckets[b.name] }

func (b memoryBucket) Get(key []byte) []byte {
	v, ok := b.data()[string(key)]
	if !ok {
		return nil
	}
	return v
}

func (b memoryBucket) Put(key, val []byte) error {
	cp := make([]byte, len(val))
	copy(cp, val)
	b.data()[string(key)] = cp
	return nil
}

func (b memoryBucket) Delete(key []byte) error {
	delete(b.data(), string(key))
	return nil
}

func (b memoryBucket) ForEach(fn func(k, v []byte) error) error {
	data := b.data()
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := fn([]byte(k), data[k]); err != nil {
			return err
		}
	}
	return nil
}
