package enterprise

import (
	"github.com/open-auto-intel/agent-neo/internal/enterprise/queue"
)

// Capabilities describes what a worker can execute.
type Capabilities struct {
	SSHHosts    []string `yaml:"ssh_hosts"`
	Languages   []string `yaml:"languages"`
	Tools       []string `yaml:"tools"`
	LLMProvider string   `yaml:"llm_provider"`
}

// CanHandle returns true if this worker's capabilities satisfy the work item's requirements.
func (c *Capabilities) CanHandle(req queue.Requirements) bool {
	// Check SSH hosts — worker must have access to all required hosts
	for _, required := range req.SSHHosts {
		found := false
		for _, have := range c.SSHHosts {
			if have == required || have == "*" {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	// Check languages — worker must support at least one required language
	if len(req.Languages) > 0 {
		found := false
		for _, required := range req.Languages {
			for _, have := range c.Languages {
				if have == required || have == "*" {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return false
		}
	}

	// Check tools — worker must have all required tools
	for _, required := range req.Tools {
		found := false
		for _, have := range c.Tools {
			if have == required || have == "*" {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	return true
}

// ToRequirements converts capabilities to a requirements filter for queue dequeue.
func (c *Capabilities) ToRequirements() queue.Requirements {
	return queue.Requirements{
		SSHHosts:  c.SSHHosts,
		Languages: c.Languages,
		Tools:     c.Tools,
	}
}
