package savedobjects

import (
	"context"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

const (
	// Key layout: bucket markers under so-bucket!<name>, documents under
	// so!<bucket>!<key>. Kibana index names never contain '!'.
	etcdBucketPrefix = "so-bucket!"
	etcdDataPrefix   = "so!"
	etcdSep          = "!"

	etcdOpTimeout = 5 * time.Second
)

// EtcdKV is the slice of clientv3.KV the engine consumes; *clientv3.Client
// satisfies it, and tests inject a map-backed fake.
type EtcdKV interface {
	Get(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error)
	Put(ctx context.Context, key, val string, opts ...clientv3.OpOption) (*clientv3.PutResponse, error)
	Delete(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error)
}

// etcdEngine stores buckets in an etcd cluster so multiple proxy replicas
// share one saved-object dataset (HA). Transactions serialize through a
// process-local lock; concurrent writers on other replicas are last-write-wins,
// which Kibana's low-rate saved-object traffic tolerates (see ADR).
type etcdEngine struct {
	kv     EtcdKV
	closer io.Closer
	mu     sync.RWMutex
}

// NewEtcdEngine wraps an etcd KV. closer (usually the *clientv3.Client) is
// closed with the engine; pass nil when the caller owns the client.
func NewEtcdEngine(kv EtcdKV, closer io.Closer) Engine {
	return &etcdEngine{kv: kv, closer: closer}
}

func (e *etcdEngine) View(fn func(Tx) error) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.run(fn)
}

func (e *etcdEngine) Update(fn func(Tx) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.run(fn)
}

func (e *etcdEngine) run(fn func(Tx) error) error {
	tx, err := newEtcdTx(e.kv)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.err
}

func (e *etcdEngine) Close() error {
	if e.closer != nil {
		return e.closer.Close()
	}
	return nil
}

// etcdTx snapshots the bucket set up front (markers are few and tiny) and
// records the first backend failure so View/Update surface it even when the
// store logic swallows nil buckets.
type etcdTx struct {
	kv      EtcdKV
	buckets map[string]bool
	err     error
}

func newEtcdTx(kv EtcdKV) (*etcdTx, error) {
	ctx, cancel := opCtx()
	defer cancel()
	resp, err := kv.Get(ctx, etcdBucketPrefix, clientv3.WithPrefix(), clientv3.WithKeysOnly())
	if err != nil {
		return nil, err
	}
	buckets := make(map[string]bool, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		buckets[strings.TrimPrefix(string(kv.Key), etcdBucketPrefix)] = true
	}
	return &etcdTx{kv: kv, buckets: buckets}, nil
}

func opCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), etcdOpTimeout)
}

func (t *etcdTx) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

func (t *etcdTx) Bucket(name []byte) Bucket {
	if !t.buckets[string(name)] {
		return nil
	}
	return etcdBucket{tx: t, name: string(name)}
}

func (t *etcdTx) CreateBucketIfNotExists(name []byte) (Bucket, error) {
	if !t.buckets[string(name)] {
		ctx, cancel := opCtx()
		defer cancel()
		if _, err := t.kv.Put(ctx, etcdBucketPrefix+string(name), ""); err != nil {
			t.fail(err)
			return nil, err
		}
		t.buckets[string(name)] = true
	}
	return etcdBucket{tx: t, name: string(name)}, nil
}

func (t *etcdTx) DeleteBucket(name []byte) error {
	if !t.buckets[string(name)] {
		return errBucketNotFound
	}
	ctx, cancel := opCtx()
	defer cancel()
	if _, err := t.kv.Delete(ctx, etcdDataPrefix+string(name)+etcdSep, clientv3.WithPrefix()); err != nil {
		t.fail(err)
		return err
	}
	if _, err := t.kv.Delete(ctx, etcdBucketPrefix+string(name)); err != nil {
		t.fail(err)
		return err
	}
	delete(t.buckets, string(name))
	return nil
}

func (t *etcdTx) ForEachBucket(fn func(name []byte) error) error {
	names := make([]string, 0, len(t.buckets))
	for name := range t.buckets {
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

type etcdBucket struct {
	tx   *etcdTx
	name string
}

func (b etcdBucket) key(k []byte) string { return etcdDataPrefix + b.name + etcdSep + string(k) }

func (b etcdBucket) Get(key []byte) []byte {
	ctx, cancel := opCtx()
	defer cancel()
	resp, err := b.tx.kv.Get(ctx, b.key(key))
	if err != nil {
		b.tx.fail(err)
		return nil
	}
	if len(resp.Kvs) == 0 {
		return nil
	}
	return resp.Kvs[0].Value
}

func (b etcdBucket) Put(key, val []byte) error {
	ctx, cancel := opCtx()
	defer cancel()
	if _, err := b.tx.kv.Put(ctx, b.key(key), string(val)); err != nil {
		b.tx.fail(err)
		return err
	}
	return nil
}

func (b etcdBucket) Delete(key []byte) error {
	ctx, cancel := opCtx()
	defer cancel()
	if _, err := b.tx.kv.Delete(ctx, b.key(key)); err != nil {
		b.tx.fail(err)
		return err
	}
	return nil
}

func (b etcdBucket) ForEach(fn func(k, v []byte) error) error {
	ctx, cancel := opCtx()
	defer cancel()
	prefix := etcdDataPrefix + b.name + etcdSep
	resp, err := b.tx.kv.Get(ctx, prefix, clientv3.WithPrefix(), clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend))
	if err != nil {
		b.tx.fail(err)
		return err
	}
	for _, kv := range resp.Kvs {
		if err := fn([]byte(strings.TrimPrefix(string(kv.Key), prefix)), kv.Value); err != nil {
			return err
		}
	}
	return nil
}
