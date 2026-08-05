//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/savedobjects"
)

// TestEtcdStoreEndToEnd runs the saved-object store against a real etcd
// (docker/docker-compose.test.yml provides one). Skips when unreachable.
func TestEtcdStoreEndToEnd(t *testing.T) {
	endpoints := []string{"http://localhost:2379"}
	if env := os.Getenv("ETCD_ENDPOINTS"); env != "" {
		endpoints = []string{env}
	}
	cli, err := clientv3.New(clientv3.Config{Endpoints: endpoints, DialTimeout: 2 * time.Second})
	if err != nil {
		t.Skipf("etcd client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := cli.Status(ctx, endpoints[0]); err != nil {
		cli.Close()
		t.Skipf("etcd unreachable at %v: %v", endpoints, err)
	}

	store := savedobjects.NewWithEngine(savedobjects.NewEtcdEngine(cli, cli))
	t.Cleanup(func() { store.Close() })

	index := fmt.Sprintf(".kibana_it_%d", time.Now().UnixNano())
	if err := store.CreateIndex(index); err != nil {
		t.Fatalf("CreateIndex: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIndex(index) })

	if _, err := store.Put(index, "dash-1", json.RawMessage(`{"title":"etcd e2e"}`)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rec, err := store.Get(index, "dash-1")
	if err != nil || rec.Version != 1 {
		t.Fatalf("Get = %+v, %v; want version 1", rec, err)
	}

	if _, err := store.Put(index, "dash-1", json.RawMessage(`{"title":"etcd e2e v2"}`)); err != nil {
		t.Fatalf("Put v2: %v", err)
	}
	rec, _ = store.Get(index, "dash-1")
	if rec.Version != 2 {
		t.Errorf("version = %d, want 2", rec.Version)
	}

	// A second store instance (another "replica") must see the same data.
	cli2, err := clientv3.New(clientv3.Config{Endpoints: endpoints, DialTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("second client: %v", err)
	}
	replica := savedobjects.NewWithEngine(savedobjects.NewEtcdEngine(cli2, cli2))
	t.Cleanup(func() { replica.Close() })
	rec, err = replica.Get(index, "dash-1")
	if err != nil || rec.Version != 2 {
		t.Fatalf("replica Get = %+v, %v; want shared version 2", rec, err)
	}

	clone := index + "_clone"
	if err := store.CloneIndex(index, clone); err != nil {
		t.Fatalf("CloneIndex: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIndex(clone) })
	if _, err := replica.Get(clone, "dash-1"); err != nil {
		t.Fatalf("replica Get from clone: %v", err)
	}

	resp, err := store.Search(index, strings.NewReader(`{"query":{"term":{"title":"etcd e2e v2"}}}`))
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Hits.Total.Value != 1 {
		t.Errorf("search total = %d, want 1", resp.Hits.Total.Value)
	}

	if err := store.Delete(index, "dash-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(index, "dash-1"); err == nil {
		t.Error("Get after Delete must fail")
	}
}
