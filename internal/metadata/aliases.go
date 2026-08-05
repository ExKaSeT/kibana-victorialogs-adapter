package metadata

import "net/http"

func (r *Registry) aliasesHandler(w http.ResponseWriter, _ *http.Request) error {
	result := make(map[string]any)
	for alias, streams := range r.aliases {
		aliases := make([]any, 0, len(streams))
		for _, s := range streams {
			aliases = append(aliases, map[string]any{
				"alias": alias,
				"index": s,
			})
		}
		for _, s := range streams {
			result[s] = map[string]any{"aliases": aliases}
		}
	}

	writeJSON(w, http.StatusOK, result)
	return nil
}
