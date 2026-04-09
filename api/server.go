// Package api provides the HTTP API for Agent Neo.
// All capabilities are exposed: status, webhooks, MCP, gossip, graph, queue, costs.
package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"
)

// StatusProvider gives the API access to coordinator state.
type StatusProvider interface {
	GetStatus() Status
}

// Status is the current agent state.
type Status struct {
	Timestamp      time.Time       `json:"timestamp"`
	Uptime         string          `json:"uptime"`
	Version        string          `json:"version"`
	AutonomyLevel  int             `json:"autonomy_level"`
	AutonomyName   string          `json:"autonomy_name"`
	ObserversUp    int             `json:"observers_up"`
	ObserversTotal int             `json:"observers_total"`
	LastSweep      time.Time       `json:"last_sweep"`
	SweepCount     int64           `json:"sweep_count"`
	IncidentsOpen  int             `json:"incidents_open"`
	IncidentsTotal int64           `json:"incidents_total"`
	Paused         bool            `json:"paused"`
	Tier3Enabled   bool            `json:"tier3_enabled"`
	Services       []ServiceStatus `json:"services"`
	Correlations   int             `json:"active_correlations"`
	GraphEntities  int             `json:"graph_entities"`
	HuntQueue      int             `json:"hunt_queue_pending"`
	GossipPeers    int             `json:"gossip_peers"`
}

// ServiceStatus is the observed state of a single service.
type ServiceStatus struct {
	Name    string `json:"name"`
	Healthy bool   `json:"healthy"`
	Signals int    `json:"signals"`
}

// Server is the Agent Neo HTTP API.
type Server struct {
	addr     string
	status   StatusProvider
	startAt  time.Time
	Mux      *http.ServeMux // exported so MCP + gossip can register routes
	alertCh  chan []byte
	gitlabCh chan []byte
	githubCh chan []byte
}

// New creates a new API server.
func New(addr string, status StatusProvider) *Server {
	s := &Server{
		addr:     addr,
		status:   status,
		startAt:  time.Now(),
		Mux:      http.NewServeMux(),
		alertCh:  make(chan []byte, 100),
		gitlabCh: make(chan []byte, 100),
		githubCh: make(chan []byte, 100),
	}

	// Core
	s.Mux.HandleFunc("/api/neo/health", s.handleHealth)
	s.Mux.HandleFunc("/api/neo/status", s.handleStatus)
	s.Mux.HandleFunc("/api/neo/version", s.handleVersion)

	// Webhooks
	s.Mux.HandleFunc("/api/neo/alert", s.handleGrafanaWebhook)
	s.Mux.HandleFunc("/api/neo/gitlab", s.handleGitLabWebhook)
	s.Mux.HandleFunc("/api/neo/github", s.handleGitHubWebhook)
	s.Mux.HandleFunc("/api/neo/webhook", s.handleGenericWebhook)

	return s
}

// SetStatusProvider sets the coordinator as the status provider.
func (s *Server) SetStatusProvider(sp StatusProvider) { s.status = sp }

// AlertCh returns the channel for received Grafana alert payloads.
func (s *Server) AlertCh() <-chan []byte { return s.alertCh }

// GitLabCh returns the channel for received GitLab event payloads.
func (s *Server) GitLabCh() <-chan []byte { return s.gitlabCh }

// GitHubCh returns the channel for received GitHub event payloads.
func (s *Server) GitHubCh() <-chan []byte { return s.githubCh }

// Serve starts the HTTP server. Blocks until ctx is cancelled.
func (s *Server) Serve(ctx context.Context) error {
	srv := &http.Server{
		Addr:    s.addr,
		Handler: s.Mux,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Printf("[neo] API listening on %s", s.addr)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// --- Core endpoints ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"name":    "Agent Neo",
		"brand":   "A.I. Recon",
		"version": "0.1.0",
		"full":    "Automated Intelligent Reconnaissance",
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.status != nil {
		json.NewEncoder(w).Encode(s.status.GetStatus())
	} else {
		json.NewEncoder(w).Encode(Status{
			Timestamp:     time.Now(),
			Uptime:        time.Since(s.startAt).Round(time.Second).String(),
			Version:       "0.1.0",
			AutonomyName:  "starting",
		})
	}
}

// --- Webhook endpoints ---

func (s *Server) handleGrafanaWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	payload := readBody(r, 1<<20)
	if len(payload) > 0 {
		select {
		case s.alertCh <- payload:
			log.Printf("[neo] grafana webhook (%d bytes)", len(payload))
		default:
			log.Printf("WARN api => grafana alert channel full")
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGitLabWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	payload := readBody(r, 1<<20)
	if len(payload) > 0 {
		select {
		case s.gitlabCh <- payload:
			log.Printf("[neo] gitlab webhook (%d bytes)", len(payload))
		default:
			log.Printf("WARN api => gitlab webhook channel full")
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	payload := readBody(r, 1<<20)
	if len(payload) > 0 {
		select {
		case s.githubCh <- payload:
			log.Printf("[neo] github webhook (%d bytes)", len(payload))
		default:
			log.Printf("WARN api => github webhook channel full")
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGenericWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	payload := readBody(r, 1<<20)
	if len(payload) > 0 {
		log.Printf("[neo] generic webhook (%d bytes)", len(payload))
		// TODO: route to appropriate handler based on content/headers
	}
	w.WriteHeader(http.StatusOK)
}

func readBody(r *http.Request, maxBytes int64) []byte {
	r.Body = http.MaxBytesReader(nil, r.Body, maxBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil
	}
	return data
}
