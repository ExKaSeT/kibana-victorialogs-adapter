package metadata

import "net/http"

type catIndexEntry struct {
	Health       string `json:"health"`
	Status       string `json:"status"`
	Index        string `json:"index"`
	UUID         string `json:"uuid"`
	Pri          int    `json:"pri"`
	Rep          int    `json:"rep"`
	DocsCount    string `json:"docs.count"`
	DocsDeleted  string `json:"docs.deleted"`
	StoreSize    string `json:"store.size"`
	PriStoreSize string `json:"pri.store.size"`
}

func (r *Registry) catIndices(w http.ResponseWriter, _ *http.Request) error {
	entries := make([]catIndexEntry, 0, len(r.streams))
	for _, stream := range r.streams {
		entries = append(entries, catIndexEntry{
			Health:       "green",
			Status:       "open",
			Index:        stream,
			UUID:         "stub-uuid",
			Pri:          1,
			Rep:          0,
			DocsCount:    "0",
			DocsDeleted:  "0",
			StoreSize:    "0b",
			PriStoreSize: "0b",
		})
	}

	writeJSON(w, http.StatusOK, entries)
	return nil
}
