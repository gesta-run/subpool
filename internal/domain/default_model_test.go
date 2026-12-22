package domain

import "testing"

func TestDefaultModelValidate(t *testing.T) {
	for _, test := range []struct {
		choice DefaultModel
		valid  bool
	}{
		{DefaultModel{"gpt-example", "high"}, true},
		{DefaultModel{"gpt-example", ""}, false},
		{DefaultModel{"", "high"}, false},
		{DefaultModel{DefaultModelAlias, "high"}, false},
		{DefaultModel{"Bad Model", "high"}, false},
	} {
		if err := test.choice.Validate(); (err == nil) != test.valid {
			t.Errorf("%+v: err=%v", test.choice, err)
		}
	}
}
