package gossip

import (
	"encoding/json"
	"io"
	"net/http"
)

// Transport adds gossip HTTP endpoints to an existing mux.
func RegisterRoutes(mux *http.ServeMux, protocol *Protocol) {
	mux.HandleFunc("/api/neo/gossip/receive", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var msg Message
		if json.Unmarshal(body, &msg) != nil {
			http.Error(w, "invalid message", http.StatusBadRequest)
			return
		}

		protocol.HandleMessage(r.Context(), msg)
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/neo/gossip/request", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var msg Message
		if json.Unmarshal(body, &msg) != nil {
			http.Error(w, "invalid message", http.StatusBadRequest)
			return
		}

		response := protocol.HandleFileRequest(msg)
		if response == nil {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	})

	mux.HandleFunc("/api/neo/gossip/peers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(protocol.KnownPeers())
	})

	mux.HandleFunc("/api/neo/gossip/state", func(w http.ResponseWriter, r *http.Request) {
		state := protocol.state
		state.mu.RLock()
		resp := map[string]interface{}{
			"worker_id":  state.WorkerID,
			"version":    state.Version,
			"peers":      len(state.Peers),
			"files":      len(state.Files),
			"rejected":   len(state.Rejected),
			"canaries":   len(state.Canaries),
		}
		state.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	})
}
