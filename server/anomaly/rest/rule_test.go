package rest

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/anomaly/types"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/stretchr/testify/require"
)

func TestValidateWindowRuleSpec(t *testing.T) {
	mod := &composeTypes.Module{
		Fields: composeTypes.ModuleFieldSet{
			{Name: "severity", Kind: "Number"},
			{Name: "messageTemplate", Kind: "Text"},
		},
	}

	require.NoError(t, validateRuleSpec(mod, "count", "error_spike", 3, nil))
	require.NoError(t, validateRuleSpec(mod, "messageTemplate", "new_pattern", 3, types.FindingExplanation{"windowSec": float64(60)}))
	require.Error(t, validateRuleSpec(mod, "count", "error_spike", 0, nil), "threshold <= 0 must fail")
	require.Error(t, validateRuleSpec(mod, "count", "error_spike", 3, types.FindingExplanation{"windowSec": float64(5)}), "windowSec < 10 must fail")
	require.Error(t, validateRuleSpec(mod, "severity", "error_spike", 3, nil), "spike requires count field")
	require.Error(t, validateRuleSpec(mod, "count", "new_pattern", 3, nil), "new_pattern requires messageTemplate")
	require.Error(t, validateRuleSpec(mod, "missing", "zscore", 3, nil), "unknown module field must fail")
	require.Error(t, validateRuleSpec(mod, "severity", "unknown_detector", 3, nil), "unknown detector must fail")
	require.NoError(t, validateRuleSpec(mod, "severity", "zscore", 3, nil))
}
