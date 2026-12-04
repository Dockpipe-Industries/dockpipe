package application

import (
	"strings"
	"testing"
)

func TestDependencyCommandNeverAdmitsUpdateOrMisplacedFlags(t *testing.T) {
	for _, arguments := range [][]string{
		{"apply"}, {"plan"}, {"inventory", "--report", "other.json"},
		{"assess", "--pin", "1.0"}, {"inventory", "--timeout-seconds", "999"},
		{"plan", "--dry-run", "--resolver", "other"},
	} {
		if err := cmdDependency(arguments); err == nil {
			t.Fatalf("unsafe or ambiguous command accepted: %v", arguments)
		}
	}
}

func TestDependencyInventoryReportOutputValidation(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{
			args: []string{"assess", "--report-output", "other.json"},
			want: "--report-output is not supported by dependency assess",
		},
		{
			args: []string{"inventory", "--report-output", "relative.json"},
			want: "--report-output requires an absolute file path",
		},
		{
			args: []string{"inventory", "--report-output="},
			want: "--report-output requires an absolute file path",
		},
	} {
		if err := cmdDependency(test.args); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("dependency %v: got %v, want %q", test.args, err, test.want)
		}
	}
}
