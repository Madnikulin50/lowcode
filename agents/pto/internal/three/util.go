package three

import (
	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func assetsRead(name string) ([]byte, error) {
	return assets.FS.ReadFile(name)
}

func parseJSONPreservingNumbers(text string) (any, error) {
	return canonjson.ParseCanonical([]byte(text))
}

var _ = pyx.M{}
