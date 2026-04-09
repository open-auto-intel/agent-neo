// KnowledgeBase skill — indexes architecture docs into Qdrant for RAG retrieval.
// Chunks markdown files by section (## headers), embeds via FastEmbed, stores in Qdrant.
// Query returns the most relevant chunks for a given question/signal context.
package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const knowledgeCollection = "neo_knowledge"

type KnowledgeBaseSkill struct {
	embedURL  string
	qdrantURL string
	client    *http.Client
}

func NewKnowledgeBaseSkill(embedURL, qdrantURL string) *KnowledgeBaseSkill {
	return &KnowledgeBaseSkill{
		embedURL:  embedURL,
		qdrantURL: qdrantURL,
		client:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *KnowledgeBaseSkill) Name() string        { return "knowledge-base" }
func (s *KnowledgeBaseSkill) Description() string  { return "RAG knowledge base: index docs, query for relevant context, rebuild index" }

func (s *KnowledgeBaseSkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "index":
		return s.indexDocs(ctx, input["root"])
	case "query":
		return s.query(ctx, input["text"], input["limit"])
	case "stats":
		return s.stats(ctx)
	default:
		return Result{Success: false, Output: "op must be: index, query, stats"}, nil
	}
}

// indexDocs chunks and embeds all architecture docs from the monorepo.
func (s *KnowledgeBaseSkill) indexDocs(ctx context.Context, root string) (Result, error) {
	if root == "" {
		root = ".."
	}

	// Ensure collection exists
	s.ensureCollection(ctx)

	// Find all docs to index
	docPaths := []string{
		filepath.Join(root, "CLAUDE.md"),
	}

	// NEO.md files from all services
	services := []string{
		// Service directories are discovered from neo.yaml
	}
	for _, svc := range services {
		docPaths = append(docPaths, filepath.Join(root, svc, "NEO.md"))
	}

	// Schema (SQL DDL — ground truth for DB structure)
	docPaths = append(docPaths, filepath.Join(root, "tools/sql/schema.sql"))

	// NOTE: Plans are NOT indexed — they describe intent, not reality.
	// Only index docs that reflect the current state of the system.

	// Key code files — just the headers/comments for architecture understanding
	codeFiles := []string{
		// Critical files auto-discovered from service directories
		// Critical files are discovered from service directories
		filepath.Join(root, "common-lib/guardrails/guardrails.go"),
		filepath.Join(root, "common-lib/simulate/simulate.go"),
	}

	totalChunks := 0
	var sb strings.Builder

	// Index markdown docs
	for _, path := range docPaths {
		chunks, err := chunkMarkdown(path)
		if err != nil {
			continue
		}
		indexed := 0
		for _, chunk := range chunks {
			if len(chunk.Content) < 50 {
				continue // skip tiny chunks
			}
			if err := s.indexChunk(ctx, chunk); err != nil {
				continue
			}
			indexed++
		}
		totalChunks += indexed
		sb.WriteString(fmt.Sprintf("  %s: %d chunks\n", filepath.Base(path), indexed))
	}

	// Index code file doc comments
	for _, path := range codeFiles {
		chunks := chunkGoComments(path)
		indexed := 0
		for _, chunk := range chunks {
			if err := s.indexChunk(ctx, chunk); err != nil {
				continue
			}
			indexed++
		}
		totalChunks += indexed
		if indexed > 0 {
			sb.WriteString(fmt.Sprintf("  %s: %d chunks\n", filepath.Base(path), indexed))
		}
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Indexed %d chunks:\n%s", totalChunks, sb.String()),
		Data:    map[string]string{"chunks": fmt.Sprintf("%d", totalChunks)},
	}, nil
}

// query searches the knowledge base for relevant context.
func (s *KnowledgeBaseSkill) query(ctx context.Context, text, limitStr string) (Result, error) {
	if text == "" {
		return Result{Success: false, Output: "text required"}, nil
	}

	limit := 5
	if limitStr != "" {
		fmt.Sscanf(limitStr, "%d", &limit)
	}

	vec, err := s.embed(ctx, text)
	if err != nil {
		return Result{Success: false, Output: "embed: " + err.Error()}, nil
	}

	vec64 := make([]float64, len(vec))
	for i, v := range vec {
		vec64[i] = float64(v)
	}

	payload := map[string]interface{}{
		"vector":       vec64,
		"limit":        limit,
		"with_payload": true,
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points/search", s.qdrantURL, knowledgeCollection)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: "search: " + err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Result []struct {
			Score   float64                `json:"score"`
			Payload map[string]interface{} `json:"payload"`
		} `json:"result"`
	}
	json.Unmarshal(body, &result)

	var sb strings.Builder
	for i, r := range result.Result {
		source, _ := r.Payload["source"].(string)
		section, _ := r.Payload["section"].(string)
		content, _ := r.Payload["content"].(string)
		if len(content) > 500 {
			content = content[:500] + "..."
		}
		sb.WriteString(fmt.Sprintf("--- Match %d (score=%.3f, %s/%s) ---\n%s\n\n",
			i+1, r.Score, source, section, content))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

// QueryForContext returns raw text chunks for injection into LLM prompts.
func (s *KnowledgeBaseSkill) QueryForContext(ctx context.Context, text string, limit int) (string, error) {
	result, err := s.query(ctx, text, fmt.Sprintf("%d", limit))
	if err != nil {
		return "", err
	}
	return result.Output, nil
}

func (s *KnowledgeBaseSkill) stats(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/collections/%s", s.qdrantURL, knowledgeCollection), nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var info struct {
		Result struct {
			PointsCount  int `json:"points_count"`
			VectorsCount int `json:"vectors_count"`
		} `json:"result"`
	}
	json.Unmarshal(body, &info)

	return Result{
		Success: true,
		Output:  fmt.Sprintf("neo_knowledge: %d chunks indexed", info.Result.PointsCount),
		Data:    map[string]string{"chunks": fmt.Sprintf("%d", info.Result.PointsCount)},
	}, nil
}

func (s *KnowledgeBaseSkill) ensureCollection(ctx context.Context) {
	payload := map[string]interface{}{
		"vectors": map[string]interface{}{
			"size":     768,
			"distance": "Cosine",
		},
	}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "PUT", fmt.Sprintf("%s/collections/%s", s.qdrantURL, knowledgeCollection), bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := s.client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
}

func (s *KnowledgeBaseSkill) indexChunk(ctx context.Context, chunk docChunk) error {
	vec, err := s.embed(ctx, chunk.Content)
	if err != nil {
		return err
	}

	vec64 := make([]float64, len(vec))
	for i, v := range vec {
		vec64[i] = float64(v)
	}

	// Use content hash as ID
	hash := sha256.Sum256([]byte(chunk.Source + chunk.Section + chunk.Content))
	id := int64(hash[0])<<56 | int64(hash[1])<<48 | int64(hash[2])<<40 | int64(hash[3])<<32 |
		int64(hash[4])<<24 | int64(hash[5])<<16 | int64(hash[6])<<8 | int64(hash[7])

	if id < 0 {
		id = -id
	}

	payload := map[string]interface{}{
		"points": []map[string]interface{}{
			{
				"id":     id,
				"vector": vec64,
				"payload": map[string]string{
					"source":  chunk.Source,
					"section": chunk.Section,
					"content": chunk.Content,
				},
			},
		},
	}
	data, _ := json.Marshal(payload)

	url := fmt.Sprintf("%s/collections/%s/points", s.qdrantURL, knowledgeCollection)
	req, _ := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (s *KnowledgeBaseSkill) embed(ctx context.Context, text string) ([]float32, error) {
	payload := map[string]interface{}{"input": []string{text}}
	data, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", s.embedURL+"/embed", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	if len(result.Embeddings) == 0 {
		return nil, fmt.Errorf("no embeddings returned")
	}
	return result.Embeddings[0], nil
}

type docChunk struct {
	Source  string // filename
	Section string // ## header
	Content string // section content
}

// chunkMarkdown splits a markdown file by ## headers into chunks.
func chunkMarkdown(path string) ([]docChunk, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Use parent dir + filename so NEO.md chunks are distinguishable by service
	dir := filepath.Base(filepath.Dir(path))
	base := filepath.Base(path)
	source := base
	if base == "NEO.md" {
		source = dir + "/" + base
	}
	lines := strings.Split(string(data), "\n")

	var chunks []docChunk
	currentSection := "intro"
	var currentContent strings.Builder

	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			// Flush previous section
			if currentContent.Len() > 0 {
				chunks = append(chunks, docChunk{
					Source:  source,
					Section: currentSection,
					Content: strings.TrimSpace(currentContent.String()),
				})
				currentContent.Reset()
			}
			currentSection = strings.TrimPrefix(line, "## ")
		} else {
			currentContent.WriteString(line + "\n")
		}
	}

	// Flush last section
	if currentContent.Len() > 0 {
		chunks = append(chunks, docChunk{
			Source:  source,
			Section: currentSection,
			Content: strings.TrimSpace(currentContent.String()),
		})
	}

	// Split large chunks (>2000 chars) into sub-chunks
	var result []docChunk
	for _, chunk := range chunks {
		if len(chunk.Content) > 2000 {
			parts := splitByParagraph(chunk.Content, 2000)
			for i, part := range parts {
				result = append(result, docChunk{
					Source:  chunk.Source,
					Section: fmt.Sprintf("%s (part %d)", chunk.Section, i+1),
					Content: part,
				})
			}
		} else {
			result = append(result, chunk)
		}
	}

	return result, nil
}

// chunkGoComments extracts doc comments and function signatures from Go files.
func chunkGoComments(path string) []docChunk {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	source := filepath.Base(path)
	lines := strings.Split(string(data), "\n")

	var chunks []docChunk
	var commentBlock strings.Builder
	var funcName string

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Collect comment blocks
		if strings.HasPrefix(trimmed, "//") {
			commentBlock.WriteString(trimmed + "\n")
			continue
		}

		// If we hit a func after comments, save as a chunk
		if strings.HasPrefix(trimmed, "func ") && commentBlock.Len() > 50 {
			funcName = trimmed
			if idx := strings.Index(funcName, "{"); idx > 0 {
				funcName = funcName[:idx]
			}
			chunks = append(chunks, docChunk{
				Source:  source,
				Section: funcName,
				Content: commentBlock.String() + funcName,
			})
			commentBlock.Reset()
		} else if !strings.HasPrefix(trimmed, "//") {
			// Non-comment, non-func line — reset comment block if small
			if commentBlock.Len() < 50 {
				commentBlock.Reset()
			}
		}
		_ = i
	}

	return chunks
}

func splitByParagraph(text string, maxLen int) []string {
	paragraphs := strings.Split(text, "\n\n")
	var parts []string
	var current strings.Builder

	for _, p := range paragraphs {
		if current.Len()+len(p) > maxLen && current.Len() > 0 {
			parts = append(parts, strings.TrimSpace(current.String()))
			current.Reset()
		}
		current.WriteString(p + "\n\n")
	}
	if current.Len() > 0 {
		parts = append(parts, strings.TrimSpace(current.String()))
	}
	return parts
}
