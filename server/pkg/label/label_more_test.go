package label

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/label/types"
	"github.com/stretchr/testify/require"
)

func TestParseStrings_MoreCases(t *testing.T) {
	req := require.New(t)

	t.Run("numeric value", func(t *testing.T) {
		result, err := ParseStrings([]string{"count=42"})
		req.NoError(err)
		req.Equal("42", result["count"].Val)
	})

	t.Run("empty array", func(t *testing.T) {
		result, err := ParseStrings([]string{`arr=[]`})
		req.NoError(err)
		req.Equal([]string{}, result["arr"].Values)
	})

	t.Run("single element array", func(t *testing.T) {
		result, err := ParseStrings([]string{`arr=["single"]`})
		req.NoError(err)
		req.Equal([]string{"single"}, result["arr"].Values)
	})

	t.Run("value with equals sign", func(t *testing.T) {
		result, err := ParseStrings([]string{"formula=a=b"})
		req.NoError(err)
		req.Equal("a=b", result["formula"].Val)
	})

	t.Run("single quoted value", func(t *testing.T) {
		result, err := ParseStrings([]string{`name='quoted'`})
		req.NoError(err)
		req.Equal("'quoted'", result["name"].Val)
	})

	t.Run("mixed labels", func(t *testing.T) {
		result, err := ParseStrings([]string{
			"name=John",
			`tags=["admin","user"]`,
			"active=true",
		})
		req.NoError(err)
		req.Len(result, 3)
		req.Equal("John", result["name"].Val)
		req.Equal([]string{"admin", "user"}, result["tags"].Values)
		req.Equal("true", result["active"].Val)
	})

	t.Run("whitespace in value", func(t *testing.T) {
		result, err := ParseStrings([]string{"name=hello world"})
		req.NoError(err)
		req.Equal("hello world", result["name"].Val)
	})
}

func TestChanged_MoreCases(t *testing.T) {
	req := require.New(t)

	t.Run("new key added", func(t *testing.T) {
		old := map[string]types.LabelValue{"a": {Val: "1"}}
		new := map[string]types.LabelValue{"a": {Val: "1"}, "b": {Val: "2"}}
		req.True(Changed(old, new))
	})

	t.Run("same keys with multi values", func(t *testing.T) {
		old := map[string]types.LabelValue{"a": {Values: []string{"1", "2"}}}
		new := map[string]types.LabelValue{"a": {Values: []string{"1", "2"}}}
		req.False(Changed(old, new))
	})

	t.Run("only old has data", func(t *testing.T) {
		old := map[string]types.LabelValue{"a": {Val: "1"}}
		new := map[string]types.LabelValue{}
		req.True(Changed(old, new))
	})

	t.Run("only new has data", func(t *testing.T) {
		old := map[string]types.LabelValue{}
		new := map[string]types.LabelValue{"a": {Val: "1"}}
		req.True(Changed(old, new))
	})

	t.Run("nil old empty new", func(t *testing.T) {
		req.False(Changed(nil, map[string]types.LabelValue{}))
	})

	t.Run("nil old with entries new", func(t *testing.T) {
		req.True(Changed(nil, map[string]types.LabelValue{"a": {Val: "1"}}))
	})

	t.Run("same multi values different order", func(t *testing.T) {
		old := map[string]types.LabelValue{"a": {Values: []string{"1", "2", "3"}}}
		new := map[string]types.LabelValue{"a": {Values: []string{"1", "2", "3"}}}
		req.False(Changed(old, new))
	})
}
