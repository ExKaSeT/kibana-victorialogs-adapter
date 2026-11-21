package savedobjects

import (
	"bytes"
	"io"
	"net/http"
	"strconv"

	bolt "go.etcd.io/bbolt"
)

// Snapshot writes a consistent copy of the database from a read transaction.
func (s *Store) Snapshot(w io.Writer) (int64, error) {
	var n int64
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		n, err = tx.WriteTo(w)
		return err
	})
	return n, err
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
			writeErr(w, http.StatusInternalServerError, "snapshot_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="savedobjects.db"`)
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		_, _ = w.Write(buf.Bytes())
	}
}
