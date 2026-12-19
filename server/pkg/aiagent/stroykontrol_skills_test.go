package aiagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// stroykontrolSkillsDir resolves the skills directory in this order:
//  1. STROYKONTROL_SKILLS_DIR env (a local clone of github.com/Madnikulin50/pnp-stroykontrol);
//  2. sibling checkout ../pnp-stroykontrol/skills next to the lowcode repo;
//  3. the committed minimal fixture under testdata (always present).
//
// The skills live in the pnp-stroykontrol repository since the agents
// extraction (specs/006-agents-external-repos); the fixture keeps this
// test green without any external clone.
func stroykontrolSkillsDir(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("STROYKONTROL_SKILLS_DIR"); dir != "" {
		return dir
	}
	for _, dir := range []string{
		"../../../pnp-stroykontrol/skills",
		filepath.Join("testdata", "stroykontrol-skills"),
	} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	t.Skip("stroykontrol skills directory not found")
	return ""
}

// the skills the stroykontrol agent ships must stay loadable
func TestStroykontrolSkillsLoad(t *testing.T) {
	dir := stroykontrolSkillsDir(t)

	skills, errs := LoadSkillDir(dir)
	require.Empty(t, errs)

	got := map[string]Skill{}
	for _, s := range skills {
		got[s.Handle] = s
		require.NotEmpty(t, s.Description, s.Handle)
		require.NotEmpty(t, s.Body, s.Handle)
		require.NotContains(t, s.Body, "data:image", s.Handle)
	}
	for _, h := range []string{"designer-analyst", "estimator", "reviser", "process-engineer", "procurement", "read-drawings", "estimator-kp"} {
		require.Contains(t, got, h)
	}
	require.Len(t, got["estimator-kp"].Resources, 1)
	require.Equal(t, "price-lists.md", got["estimator-kp"].Resources[0].Path)
	require.Contains(t, got["estimator"].Body, "НДС", "the markup scheme travels with the estimator")
	require.Contains(t, got["reviser"].Body, "НДС")
}
