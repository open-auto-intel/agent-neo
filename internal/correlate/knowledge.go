// KnowledgeGraph is the deep infrastructure map — from VARCHAR columns to datacenters.
// Entities are stored in Qdrant (semantic search) and indexed in-memory (fast traversal).
package correlate

import (
	"fmt"
	"strings"
	"sync"
)

// Relationship is a typed edge between two entities.
type Relationship struct {
	From     string            `json:"from"`
	To       string            `json:"to"`
	Type     string            `json:"type"` // runs_on, depends_on, contains, located_in, etc.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Well-known relationship types.
const (
	RelRunsOn      = "runs_on"
	RelDependsOn   = "depends_on"
	RelContains    = "contains"
	RelLocatedIn   = "located_in"
	RelOwnedBy     = "owned_by"
	RelConfiguredBy = "configured_by"
	RelExposes     = "exposes"
	RelReadsFrom   = "reads_from"
	RelWritesTo    = "writes_to"
	RelProtectedBy = "protected_by"
	RelDocumentedIn = "documented_in"
	RelReadBy      = "read_by"
	RelWrittenBy   = "written_by"
	RelContainedIn = "contained_in"
	RelVulnerable  = "vulnerable_to"
)

// KnowledgeGraph is the in-memory entity + relationship index.
// Backed by Qdrant for persistence and semantic search.
type KnowledgeGraph struct {
	mu           sync.RWMutex
	entities     map[string]*Entity        // ID → entity
	forward      map[string][]Relationship // fromID → relationships
	reverse      map[string][]Relationship // toID → relationships (reverse traversal)
}

// NewKnowledgeGraph creates an empty knowledge graph.
func NewKnowledgeGraph() *KnowledgeGraph {
	return &KnowledgeGraph{
		entities: make(map[string]*Entity),
		forward:  make(map[string][]Relationship),
		reverse:  make(map[string][]Relationship),
	}
}

// AddEntity upserts an entity.
func (g *KnowledgeGraph) AddEntity(e Entity) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.entities[e.ID] = &e
}

// AddRelationship adds a directed edge. Idempotent.
func (g *KnowledgeGraph) AddRelationship(r Relationship) {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Dedup
	for _, existing := range g.forward[r.From] {
		if existing.To == r.To && existing.Type == r.Type {
			return
		}
	}

	g.forward[r.From] = append(g.forward[r.From], r)
	g.reverse[r.To] = append(g.reverse[r.To], r)
}

// GetEntity returns an entity by ID.
func (g *KnowledgeGraph) GetEntity(id string) *Entity {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.entities[id]
}

// RelationsFrom returns all relationships originating from an entity.
func (g *KnowledgeGraph) RelationsFrom(id string) []Relationship {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.forward[id]
}

// RelationsTo returns all relationships pointing to an entity.
func (g *KnowledgeGraph) RelationsTo(id string) []Relationship {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.reverse[id]
}

// Traverse walks the graph from a starting entity, following relationship types.
// Returns all reachable entities up to maxDepth. Direction: "forward" or "reverse" or "both".
func (g *KnowledgeGraph) Traverse(startID string, maxDepth int, direction string, relTypes ...string) []*Entity {
	g.mu.RLock()
	defer g.mu.RUnlock()

	visited := make(map[string]bool)
	var result []*Entity
	g.traverseRecursive(startID, 0, maxDepth, direction, relTypes, visited, &result)
	return result
}

func (g *KnowledgeGraph) traverseRecursive(id string, depth, maxDepth int, direction string, relTypes []string, visited map[string]bool, result *[]*Entity) {
	if depth > maxDepth || visited[id] {
		return
	}
	visited[id] = true

	if depth > 0 { // don't include the start entity
		if e, ok := g.entities[id]; ok {
			*result = append(*result, e)
		}
	}

	// Forward edges
	if direction == "forward" || direction == "both" {
		for _, rel := range g.forward[id] {
			if matchRelType(rel.Type, relTypes) {
				g.traverseRecursive(rel.To, depth+1, maxDepth, direction, relTypes, visited, result)
			}
		}
	}

	// Reverse edges
	if direction == "reverse" || direction == "both" {
		for _, rel := range g.reverse[id] {
			if matchRelType(rel.Type, relTypes) {
				g.traverseRecursive(rel.From, depth+1, maxDepth, direction, relTypes, visited, result)
			}
		}
	}
}

// ImpactOf returns everything that would be affected if an entity fails.
// Walks reverse edges (who depends on this?) up to maxDepth.
func (g *KnowledgeGraph) ImpactOf(entityID string, maxDepth int) []*Entity {
	return g.Traverse(entityID, maxDepth, "reverse", RelDependsOn, RelReadsFrom, RelRunsOn)
}

// RootCausesFor finds what an entity depends on — the potential root causes.
// Walks forward edges (what does this depend on?) down to maxDepth.
func (g *KnowledgeGraph) RootCausesFor(entityID string, maxDepth int) []*Entity {
	return g.Traverse(entityID, maxDepth, "forward", RelDependsOn, RelReadsFrom, RelRunsOn)
}

// Search finds entities by type and/or name pattern.
func (g *KnowledgeGraph) Search(entityType, namePattern string) []*Entity {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var result []*Entity
	for _, e := range g.entities {
		if entityType != "" && e.Type != entityType {
			continue
		}
		if namePattern != "" && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(namePattern)) {
			continue
		}
		result = append(result, e)
	}
	return result
}

// Stats returns graph statistics.
type GraphStats struct {
	Entities      int            `json:"entities"`
	Relationships int            `json:"relationships"`
	ByType        map[string]int `json:"by_type"`
}

func (g *KnowledgeGraph) Stats() GraphStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	byType := make(map[string]int)
	for _, e := range g.entities {
		byType[e.Type]++
	}

	totalRels := 0
	for _, rels := range g.forward {
		totalRels += len(rels)
	}

	return GraphStats{
		Entities:      len(g.entities),
		Relationships: totalRels,
		ByType:        byType,
	}
}

// FormatTree produces an indented tree view starting from an entity.
func (g *KnowledgeGraph) FormatTree(rootID string, maxDepth int) string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	root := g.entities[rootID]
	if root == nil {
		return fmt.Sprintf("entity not found: %s", rootID)
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s (%s", root.Name, root.Type))
	if root.Team != "" {
		b.WriteString(", " + root.Team)
	}
	b.WriteString(")\n")

	visited := map[string]bool{rootID: true}
	g.formatTreeRecursive(&b, rootID, "", true, 0, maxDepth, visited)

	return b.String()
}

func (g *KnowledgeGraph) formatTreeRecursive(b *strings.Builder, id, prefix string, isLast bool, depth, maxDepth int, visited map[string]bool) {
	if depth >= maxDepth {
		return
	}

	// Group relationships by type
	grouped := make(map[string][]Relationship)
	for _, rel := range g.forward[id] {
		grouped[rel.Type] = append(grouped[rel.Type], rel)
	}

	groupKeys := sortedKeys(grouped)
	for gi, relType := range groupKeys {
		rels := grouped[relType]
		isLastGroup := gi == len(groupKeys)-1

		connector := "├── "
		childPrefix := prefix + "│   "
		if isLastGroup {
			connector = "└── "
			childPrefix = prefix + "    "
		}

		b.WriteString(fmt.Sprintf("%s%s%s:\n", prefix, connector, relType))

		for ri, rel := range rels {
			target := g.entities[rel.To]
			if target == nil {
				continue
			}

			isLastRel := ri == len(rels)-1
			relConnector := "├── "
			relChildPrefix := childPrefix + "│   "
			if isLastRel {
				relConnector = "└── "
				relChildPrefix = childPrefix + "    "
			}

			label := target.Name
			if target.Type != "" {
				label += " (" + target.Type + ")"
			}
			// Add key metadata inline
			for k, v := range target.Metadata {
				if k == "data_type" || k == "rows" || k == "version" || k == "expires" {
					label += fmt.Sprintf(" [%s: %s]", k, v)
				}
			}

			b.WriteString(fmt.Sprintf("%s%s%s\n", childPrefix, relConnector, label))

			if !visited[rel.To] {
				visited[rel.To] = true
				g.formatTreeRecursive(b, rel.To, relChildPrefix, isLastRel, depth+1, maxDepth, visited)
			}
		}
	}
}

func matchRelType(relType string, types []string) bool {
	if len(types) == 0 {
		return true // no filter = match all
	}
	for _, t := range types {
		if t == relType {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string][]Relationship) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Sort with a stable order that makes visual sense
	order := map[string]int{
		RelRunsOn: 0, RelDependsOn: 1, RelContains: 2, RelExposes: 3,
		RelReadsFrom: 4, RelWritesTo: 5, RelProtectedBy: 6, RelOwnedBy: 7,
		RelDocumentedIn: 8, RelConfiguredBy: 9, RelLocatedIn: 10,
	}
	for i := 0; i < len(keys)-1; i++ {
		for j := i + 1; j < len(keys); j++ {
			oi, oj := order[keys[i]], order[keys[j]]
			if oi > oj {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}
