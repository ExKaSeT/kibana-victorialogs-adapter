package savedobjects

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- store lifecycle ---

func TestStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	t.Run("create + exists", func(t *testing.T) {
		if err := s.CreateIndex("foo"); err != nil {
			t.Fatal(err)
		}
		if !s.IndexExists("foo") {
			t.Fatal("expected exists")
		}
	})
	t.Run("create idempotent", func(t *testing.T) {
		if err := s.CreateIndex("foo"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("list indices", func(t *testing.T) {
		idx := s.Indices()
		if len(idx) != 1 || idx[0] != "foo" {
			t.Fatalf("got %v", idx)
		}
	})
	t.Run("delete", func(t *testing.T) {
		if err := s.DeleteIndex("foo"); err != nil {
			t.Fatal(err)
		}
		if s.IndexExists("foo") {
			t.Fatal("should not exist after delete")
		}
	})
}

// --- CRUD ---

func TestCRUDRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "t.db"))
	defer s.Close()
	_ = s.CreateIndex(".kibana")
	body := json.RawMessage(`{"type":"dashboard","title":"x"}`)

	t.Run("put then get", func(t *testing.T) {
		r1, err := s.Put(".kibana", "dash:1", body)
		if err != nil {
			t.Fatal(err)
		}
		if r1.Version != 1 {
			t.Fatalf("version=%d", r1.Version)
		}
		got, err := s.Get(".kibana", "dash:1")
		if err != nil {
			t.Fatal(err)
		}
		if string(got.Source) != string(body) {
			t.Fatalf("source mismatch")
		}
	})
	t.Run("put bumps version", func(t *testing.T) {
		r2, _ := s.Put(".kibana", "dash:1", body)
		if r2.Version != 2 {
			t.Fatalf("version=%d", r2.Version)
		}
	})
	t.Run("update merges doc", func(t *testing.T) {
		patch := json.RawMessage(`{"doc":{"title":"updated"}}`)
		r3, err := s.Update(".kibana", "dash:1", patch)
		if err != nil {
			t.Fatal(err)
		}
		if r3.Version != 3 {
			t.Fatalf("version=%d", r3.Version)
		}
	})
	t.Run("delete then get not found", func(t *testing.T) {
		_ = s.Delete(".kibana", "dash:1")
		_, err := s.Get(".kibana", "dash:1")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
	t.Run("get from missing index", func(t *testing.T) {
		_, err := s.Get("absent", "x")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

// --- bulk ---

func TestBulk(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "t.db"))
	defer s.Close()
	_ = s.CreateIndex(".kibana")
	h := NewHandler(s)

	tests := []struct {
		name       string
		body       string
		wantErrors bool
		wantCount  int
	}{
		{
			"index + delete",
			`{"index":{"_index":".kibana","_id":"a"}}` + "\n" + `{"x":1}` + "\n" +
				`{"delete":{"_index":".kibana","_id":"a"}}` + "\n",
			false, 2,
		},
		{
			"create duplicate causes errors=true",
			`{"create":{"_index":".kibana","_id":"dup"}}` + "\n" + `{}` + "\n" +
				`{"create":{"_index":".kibana","_id":"dup"}}` + "\n" + `{}` + "\n",
			true, 2,
		},
		{
			"unknown op",
			`{"foo":{"_index":".kibana","_id":"x"}}` + "\n",
			true, 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := h.Bulk("", bytes.NewBufferString(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			if resp.Errors != tt.wantErrors {
				t.Fatalf("errors=%v want %v", resp.Errors, tt.wantErrors)
			}
			if len(resp.Items) != tt.wantCount {
				t.Fatalf("items=%d want %d", len(resp.Items), tt.wantCount)
			}
		})
	}
}

// --- search ---

func TestSearch(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "t.db"))
	defer s.Close()
	_ = s.CreateIndex(".kibana")
	_, _ = s.Put(".kibana", "a", json.RawMessage(`{"type":"dashboard","title":"x"}`))
	_, _ = s.Put(".kibana", "b", json.RawMessage(`{"type":"dashboard","title":"y"}`))
	_, _ = s.Put(".kibana", "c", json.RawMessage(`{"type":"index-pattern","title":"z"}`))

	tests := []struct {
		name string
		body string
		want int
	}{
		{"match_all", `{"query":{"match_all":{}}}`, 3},
		{"term type=dashboard", `{"query":{"term":{"type":"dashboard"}}}`, 2},
		{"terms type in [dashboard,index-pattern]", `{"query":{"terms":{"type":["dashboard","index-pattern"]}}}`, 3},
		{"ids a,c", `{"query":{"ids":{"values":["a","c"]}}}`, 2},
		{"bool must dashboard mustNot title=x", `{"query":{"bool":{"must":[{"term":{"type":"dashboard"}}],"must_not":[{"term":{"title":"x"}}]}}}`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := s.Search(".kibana", bytes.NewBufferString(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			if resp.Hits.Total.Value != tt.want {
				t.Fatalf("got %d want %d", resp.Hits.Total.Value, tt.want)
			}
		})
	}
}

// --- HTTP handler (docs, index admin, aliases, refresh, count) ---

func TestHandler(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "t.db"))
	defer s.Close()
	_ = s.CreateIndex(".kibana")
	h := NewHandler(s)

	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
	}{
		{"PUT new doc", "PUT", "/.kibana/_doc/dash:1", `{"type":"dashboard"}`, 200},
		{"GET existing", "GET", "/.kibana/_doc/dash:1", "", 200},
		{"GET missing", "GET", "/.kibana/_doc/absent", "", 404},
		{"DELETE existing", "DELETE", "/.kibana/_doc/dash:1", "", 200},
		{"_create new", "POST", "/.kibana/_create/dash:2", `{}`, 200},
		{"_create duplicate", "POST", "/.kibana/_create/dash:2", `{}`, 409},
		{"HEAD exists", "HEAD", "/.kibana", "", 200},
		{"HEAD absent", "HEAD", "/.nope", "", 404},
		{"PUT create index", "PUT", "/.newindex", "", 200},
		{"_mapping returns shape", "GET", "/.kibana/_mapping", "", 200},
		{"_settings returns shape", "GET", "/.kibana/_settings", "", 200},
		{"_refresh returns ok", "POST", "/.kibana/_refresh", "", 200},
		{"_count returns count", "POST", "/.kibana/_count", `{"query":{"match_all":{}}}`, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, bytes.NewBufferString(tt.body))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != tt.wantStatus {
				t.Fatalf("status=%d want %d body=%s", rr.Code, tt.wantStatus, rr.Body.String())
			}
			if tt.method == "GET" && rr.Code == 200 && tt.path == "/.kibana/_doc/dash:1" {
				var resp map[string]any
				_ = json.Unmarshal(rr.Body.Bytes(), &resp)
				if resp["found"] != true {
					t.Fatalf("expected found=true")
				}
			}
		})
	}
}

func TestHandler_Aliases(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "t.db"))
	defer s.Close()
	h := NewHandler(s)

	body := `{"actions":[{"add":{"index":".kibana","alias":".kibana_current"}}]}`
	req := httptest.NewRequest(http.MethodPost, "/_aliases", bytes.NewBufferString(body))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("aliases add: status=%d body=%s", rr.Code, rr.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, "/_alias", nil)
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("aliases list: status=%d", rr2.Code)
	}
	var aliases map[string]string
	_ = json.Unmarshal(rr2.Body.Bytes(), &aliases)
	if aliases[".kibana_current"] != ".kibana" {
		t.Fatalf("alias not stored: %v", aliases)
	}
}

// --- snapshot / backup ---

func snapshotStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.CreateIndex(".kibana"); err != nil {
		t.Fatalf("CreateIndex: %v", err)
	}
	if _, err := s.Put(".kibana", "dash-1", json.RawMessage(`{"title":"backup me"}`)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	return s
}

func reopenSnapshot(t *testing.T, data []byte) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	restored, err := Open(path)
	if err != nil {
		t.Fatalf("reopen snapshot: %v", err)
	}
	t.Cleanup(func() { restored.Close() })
	return restored
}

func doBackupRequest(t *testing.T, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/_savedobjects/backup", nil)
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestSnapshot(t *testing.T) {
	s := snapshotStore(t)

	var buf bytes.Buffer
	n, err := s.Snapshot(&buf)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if n <= 0 || int64(buf.Len()) != n {
		t.Fatalf("Snapshot wrote %d bytes, buffer has %d", n, buf.Len())
	}

	restored := reopenSnapshot(t, buf.Bytes())
	rec, err := restored.Get(".kibana", "dash-1")
	if err != nil {
		t.Fatalf("Get from restored snapshot: %v", err)
	}
	if !strings.Contains(string(rec.Source), "backup me") {
		t.Errorf("restored source = %s, want original document", rec.Source)
	}
}

func TestBackupHandler(t *testing.T) {
	s := snapshotStore(t)
	rec := doBackupRequest(t, BackupHandler(s))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want application/octet-stream", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "savedobjects.db") {
		t.Errorf("Content-Disposition = %q, want filename savedobjects.db", cd)
	}
	restored := reopenSnapshot(t, rec.Body.Bytes())
	if _, err := restored.Get(".kibana", "dash-1"); err != nil {
		t.Errorf("snapshot from handler not restorable: %v", err)
	}
}

func TestBackupHandlerMethodNotAllowed(t *testing.T) {
	s := snapshotStore(t)
	h := BackupHandler(s)

	req := httptest.NewRequest(http.MethodPost, "/_savedobjects/backup", nil)
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
