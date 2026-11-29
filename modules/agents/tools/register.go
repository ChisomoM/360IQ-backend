package tools

import (
	"fmt"

	"backend/modules/agents"
)

// Deps are what the read tools need. Documents may be nil; then the document
// tools are not registered.
type Deps struct {
	Documents DocumentStore // *docknow.Service
}

// ProfileToolNames are the profile read tools Register adds.
var ProfileToolNames = []string{NameMatchCompany, NameMatchPerson, NameGetCompany, NameListPeople}

// DocumentToolNames are the document read tools Register adds when Deps has a
// DocumentStore.
var DocumentToolNames = []string{NameSearchDocuments, NameReadPages}

// ReadTools builds the read tools.
func ReadTools(d Deps) []agents.Tool {
	out := []agents.Tool{newMatchCompany(), newMatchPerson(), newGetCompany(), newListPeople()}
	if d.Documents != nil {
		out = append(out, newSearchDocuments(d.Documents), newReadPages(d.Documents))
	}
	return out
}

// Register adds the read tools to the registry. Call it once at startup,
// before any agent definition that lists these tools is registered.
func Register(reg *agents.Registry, d Deps) error {
	if reg == nil {
		return fmt.Errorf("tools: no registry")
	}
	for _, t := range ReadTools(d) {
		if err := reg.RegisterTool(t); err != nil {
			return fmt.Errorf("tools: register %s: %w", t.Name(), err)
		}
	}
	return nil
}
