package vor

import (
	"encoding/json"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
)

// jsonNumber — алиас encoding/json.
type jsonNumber = json.Number

// registryForManifest — мост к rules.RegistryForManifest.
func registryForManifest(manifest pyx.M) (pyx.M, error) {
	return rules.RegistryForManifest(manifest)
}
