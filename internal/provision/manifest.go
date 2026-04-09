// Package provision handles fleet provisioning from a deployment manifest.
// A fleet manifest defines hosts, roles, and credentials. When a new host
// is added to the manifest and pushed to git, neo-agent detects the change
// and provisions the node automatically.
package provision

import (
	"encoding/json"
	"os"
)

// Fleet is the deployment manifest — hosts, roles, IPs.
type Fleet struct {
	Nodes []Node `json:"fleet"`
}

// Node is a single host in the fleet.
type Node struct {
	Host   string `json:"host"`
	IP     string `json:"ip"`
	Role   string `json:"role"`   // worker, services, monitoring, etc.
	SSHKey string `json:"ssh_key"` // path to SSH key file
}

// LoadManifest reads a fleet manifest from a JSON file.
func LoadManifest(path string) (*Fleet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fleet Fleet
	if err := json.Unmarshal(data, &fleet); err != nil {
		return nil, err
	}
	return &fleet, nil
}

// NodesByRole returns all nodes with the given role.
func (f *Fleet) NodesByRole(role string) []Node {
	var nodes []Node
	for _, n := range f.Nodes {
		if n.Role == role {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

// FindNode returns the node with the given hostname, or nil.
func (f *Fleet) FindNode(host string) *Node {
	for _, n := range f.Nodes {
		if n.Host == host {
			return &n
		}
	}
	return nil
}
