package correlate

import (
	"sync"
)

// DependencyGraph tracks relationships between infrastructure entities.
type DependencyGraph struct {
	mu    sync.RWMutex
	nodes map[string]*Node
}

// Node is an entity in the dependency graph.
type Node struct {
	Entity     Entity
	DependsOn  []*Node // what this entity needs (downstream)
	DependedBy []*Node // what needs this entity (upstream)
}

// NewDependencyGraph creates an empty graph.
func NewDependencyGraph() *DependencyGraph {
	return &DependencyGraph{nodes: make(map[string]*Node)}
}

// Build constructs the graph from entity data.
// Call this after enrichment to rebuild the graph.
func (g *DependencyGraph) Build(entities []Entity) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.nodes = make(map[string]*Node, len(entities))

	// Create all nodes first
	for _, e := range entities {
		g.nodes[e.ID] = &Node{Entity: e}
	}

	// Wire dependencies
	for _, e := range entities {
		node := g.nodes[e.ID]
		for _, depID := range e.Dependencies {
			if dep, ok := g.nodes[depID]; ok {
				node.DependsOn = append(node.DependsOn, dep)
				dep.DependedBy = append(dep.DependedBy, node)
			}
		}
	}
}

// AddEntity adds or updates a single entity in the graph.
func (g *DependencyGraph) AddEntity(e Entity) {
	g.mu.Lock()
	defer g.mu.Unlock()

	node, exists := g.nodes[e.ID]
	if !exists {
		node = &Node{}
		g.nodes[e.ID] = node
	}
	node.Entity = e

	// Rebuild this node's dependencies
	node.DependsOn = nil
	for _, depID := range e.Dependencies {
		if dep, ok := g.nodes[depID]; ok {
			node.DependsOn = append(node.DependsOn, dep)
		}
	}
}

// Impact returns all entities that would be affected if the given entity fails.
// Walks UP the dependency chain (who depends on this?).
func (g *DependencyGraph) Impact(entityID string, maxDepth int) []*Node {
	g.mu.RLock()
	defer g.mu.RUnlock()

	node, ok := g.nodes[entityID]
	if !ok {
		return nil
	}

	visited := make(map[string]bool)
	var result []*Node
	g.walkUp(node, 0, maxDepth, visited, &result)
	return result
}

func (g *DependencyGraph) walkUp(node *Node, depth, maxDepth int, visited map[string]bool, result *[]*Node) {
	if depth > maxDepth || visited[node.Entity.ID] {
		return
	}
	visited[node.Entity.ID] = true

	for _, parent := range node.DependedBy {
		*result = append(*result, parent)
		g.walkUp(parent, depth+1, maxDepth, visited, result)
	}
}

// RootCause walks DOWN the dependency chain to find what the failing entity depends on.
// If api is failing, this finds Redis → which is actually the problem.
func (g *DependencyGraph) RootCause(entityID string, maxDepth int) []*Node {
	g.mu.RLock()
	defer g.mu.RUnlock()

	node, ok := g.nodes[entityID]
	if !ok {
		return nil
	}

	visited := make(map[string]bool)
	var result []*Node
	g.walkDown(node, 0, maxDepth, visited, &result)
	return result
}

func (g *DependencyGraph) walkDown(node *Node, depth, maxDepth int, visited map[string]bool, result *[]*Node) {
	if depth > maxDepth || visited[node.Entity.ID] {
		return
	}
	visited[node.Entity.ID] = true

	for _, child := range node.DependsOn {
		*result = append(*result, child)
		g.walkDown(child, depth+1, maxDepth, visited, result)
	}
}

// Get returns a node by entity ID.
func (g *DependencyGraph) Get(entityID string) *Node {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.nodes[entityID]
}

// Entities returns all entity IDs in the graph.
func (g *DependencyGraph) Entities() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	ids := make([]string, 0, len(g.nodes))
	for id := range g.nodes {
		ids = append(ids, id)
	}
	return ids
}

// Size returns the number of entities in the graph.
func (g *DependencyGraph) Size() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.nodes)
}
