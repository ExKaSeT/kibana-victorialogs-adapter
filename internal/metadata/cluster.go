package metadata

import (
	"net/http"
	"runtime"
)

const clusterName = "kibana-vl-proxy"

func (r *Registry) clusterHealth(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"cluster_name":                     clusterName,
		"status":                           "green",
		"timed_out":                        false,
		"number_of_nodes":                  1,
		"number_of_data_nodes":             1,
		"active_primary_shards":            0,
		"active_shards":                    0,
		"relocating_shards":                0,
		"initializing_shards":              0,
		"unassigned_shards":                0,
		"delayed_unassigned_shards":        0,
		"number_of_pending_tasks":          0,
		"number_of_in_flight_fetch":        0,
		"task_max_waiting_in_queue_millis": 0,
		"active_shards_percent_as_number":  100.0,
	})
	return nil
}

// clusterSettings stubs GET /_cluster/settings, which Kibana reads during boot.
// Empty persistent/transient/defaults blocks are a valid "no custom settings" reply.
func (r *Registry) clusterSettings(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"persistent": map[string]any{},
		"transient":  map[string]any{},
		"defaults":   map[string]any{},
	})
	return nil
}

func (r *Registry) nodesInfo(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"_nodes": map[string]any{
			"total":      1,
			"successful": 1,
			"failed":     0,
		},
		"cluster_name": clusterName,
		"nodes": map[string]any{
			"proxy-node-1": map[string]any{
				"name":              "proxy-node-1",
				"version":           r.version,
				"transport_address": "127.0.0.1:9300",
				"host":              clusterName,
				"ip":                "127.0.0.1",
				"os": map[string]any{
					"available_processors": runtime.NumCPU(),
					"arch":                 runtime.GOARCH,
				},
				"jvm": map[string]any{"version": "21"},
			},
		},
	})
	return nil
}
