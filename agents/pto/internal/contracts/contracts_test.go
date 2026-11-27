package contracts

import "testing"

// TestNumericGolden — эталоны сгенерированы CPython (agent_contracts.numeric).
func TestNumericGolden(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"4.44", "4.44"},
		{"10.0", "10"},
		{"0.000", "0"},
		{"1E+3", "1000"},
		{"0.10", "0.1"},
		{"-0.00", "0"},
		{"123.4500", "123.45"},
		{"1e-5", "0.00001"},
		{".5", "0.5"},
		{"5.", "5"},
		{"0007.10", "7.1"},
		{"1E+100", "10000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"},
		{"1E+101", "executor_number_size_limit"},
		{"1e-100", "0.0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001"},
		{"1e-101", "executor_number_size_limit"},
		{"12345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901", "executor_number_size_limit"},
		{"abc", "invalid_numeric_input"},
		{"nan", "invalid_numeric_input"},
		{"inf", "invalid_numeric_input"},
		{"0", "0"},
		{"42", "42"},
	}
	for _, tc := range cases {
		got, err := Numeric(tc.in)
		if tc.want == "executor_number_size_limit" || tc.want == "invalid_numeric_input" {
			rb, ok := err.(*RuleBlock)
			if !ok || rb.Code != tc.want {
				t.Errorf("numeric(%q): got (%q,%v) want RuleBlock %s", tc.in, got, err, tc.want)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("numeric(%q): got (%q,%v) want %q", tc.in, got, err, tc.want)
		}
	}
	// None → None (в Go — пустая строка, nil-ошибка).
	if got, err := Numeric(nil); got != "" || err != nil {
		t.Errorf("numeric(nil): got %q,%v", got, err)
	}
}

func TestRuleBlockError(t *testing.T) {
	if (&RuleBlock{Code: "x"}).Error() != "x" {
		t.Error("RuleBlock.Error")
	}
}
