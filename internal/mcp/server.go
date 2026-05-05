// Package mcp exposes Neo's skill registry as an MCP (Model Context Protocol) server.
// Any MCP-compatible AI client can connect and invoke Neo's tools.
//
// Start with: neo serve --mcp (adds MCP endpoint alongside the regular API)
// Or standalone: neo mcp
//
// Protocol: JSON-RPC 2.0 over stdio or HTTP.
// Spec: https://modelcontextprotocol.io
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// Server exposes Neo skills as MCP tools.
type Server struct {
	registry *skills.Registry
	mux      *http.ServeMux
}

// New creates an MCP server backed by a skill registry.
func New(registry *skills.Registry) *Server {
	s := &Server{registry: registry, mux: http.NewServeMux()}
	s.mux.HandleFunc("/mcp/tools", s.handleListTools)
	s.mux.HandleFunc("/mcp/tools/", s.handleCallTool)
	s.mux.HandleFunc("/mcp/resources", s.handleListResources)
	s.mux.HandleFunc("/mcp/status", s.handleStatus)
	return s
}

// Handler returns the HTTP handler for mounting into an existing server.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// --- MCP types ---

type mcpTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type mcpToolCall struct {
	Arguments map[string]string `json:"arguments"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

// --- Handlers ---

// handleListTools returns all registered skills as MCP tools.
func (s *Server) handleListTools(w http.ResponseWriter, r *http.Request) {
	skillList := s.registry.List()
	tools := make([]mcpTool, 0, len(skillList))

	for _, info := range skillList {
		// Build a basic input schema — all skills take map[string]string
		schema := map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op": map[string]interface{}{
					"type":        "string",
					"description": "Operation to perform",
				},
			},
		}
		schemaJSON, _ := json.Marshal(schema)

		tools = append(tools, mcpTool{
			Name:        info.Name,
			Description: info.Description,
			InputSchema: schemaJSON,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"tools": tools,
	})
}

// handleCallTool invokes a skill by name.
// POST /mcp/tools/{skill-name}
func (s *Server) handleCallTool(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}

	// Extract skill name from path
	skillName := strings.TrimPrefix(r.URL.Path, "/mcp/tools/")
	if skillName == "" {
		http.Error(w, "skill name required in path", http.StatusBadRequest)
		return
	}

	skill, err := s.registry.Get(skillName)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(mcpToolResult{
			Content: []mcpContent{{Type: "text", Text: fmt.Sprintf("skill not found: %s", skillName)}},
			IsError: true,
		})
		return
	}

	// Parse input
	var call mcpToolCall
	if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(mcpToolResult{
			Content: []mcpContent{{Type: "text", Text: "invalid JSON body: " + err.Error()}},
			IsError: true,
		})
		return
	}

	// Execute with timeout
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	result, err := skill.Execute(ctx, call.Arguments)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mcpToolResult{
			Content: []mcpContent{{Type: "text", Text: "execution error: " + err.Error()}},
			IsError: true,
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(mcpToolResult{
		Content: []mcpContent{{Type: "text", Text: result.Output}},
		IsError: !result.Success,
	})

	log.Printf("[mcp] %s(op=%s) → success=%v (%d chars)", skillName, call.Arguments["op"], result.Success, len(result.Output))
}

// handleListResources returns available MCP resources.
func (s *Server) handleListResources(w http.ResponseWriter, r *http.Request) {
	resources := []mcpResource{
		{URI: "neo://config", Name: "Neo Configuration", Description: "Current neo.yaml configuration", MimeType: "application/yaml"},
		{URI: "neo://skills", Name: "Skill Registry", Description: "All registered skills and their descriptions", MimeType: "application/json"},
		{URI: "neo://status", Name: "Agent Status", Description: "Current agent status, incidents, last sweep", MimeType: "application/json"},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"resources": resources,
	})
}

// handleStatus returns MCP server health.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    "ok",
		"protocol":  "mcp",
		"version":   "2024-11-05",
		"skills":    len(s.registry.List()),
		"transport": "http",
	})
}
