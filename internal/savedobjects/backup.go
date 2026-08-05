package savedobjects

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
)

// Snapshot streams a consistent, restorable copy of the store to w. Returns
// ErrSnapshotUnsupported for engines without snapshot capability.
func (s *Store) Snapshot(w io.Writer) (int64, error) {
	snap, ok := s.engine.(Snapshotter)
	if !ok {
		return 0, ErrSnapshotUnsupported
	}
	return snap.Snapshot(w)
}

// BackupHandler serves GET /_savedobjects/backup: a downloadable, restorable
// snapshot of the saved-object database. The snapshot is buffered so
// Content-Length always matches the body even under concurrent writes.
func BackupHandler(s *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "backup supports GET only")
			return
		}
		var buf bytes.Buffer
		if _, err := s.Snapshot(&buf); err != nil {
			if errors.Is(err, ErrSnapshotUnsupported) {
				writeErr(w, http.StatusNotImplemented, "snapshot_unsupported",
					"configured store backend has no snapshot support; use its native tooling (e.g. etcdctl snapshot save)")
				return
			}
			writeErr(w, http.StatusInternalServerError, "snapshot_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="savedobjects.db"`)
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		_, _ = w.Write(buf.Bytes())
	}
}
