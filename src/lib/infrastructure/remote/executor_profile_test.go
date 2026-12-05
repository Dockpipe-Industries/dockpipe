package remote

import (
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestPairedCLIProfileSelectsAnExactEntryPoint(t *testing.T) {
	workdir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		profile  contract.Profile
		accepted bool
	}{
		{name: "named workflow", profile: contract.Profile{Workflow: "report"}, accepted: true},
		{name: "workflow file", profile: contract.Profile{WorkflowFile: filepath.Join(workdir, "config.yml")}, accepted: true},
		{name: "CLI argv", profile: contract.Profile{CLIArguments: []string{"get", "workdir", "--workdir", "path with spaces"}}, accepted: true},
		{name: "empty CLI argv", profile: contract.Profile{CLIArguments: []string{}}},
		{name: "mixed entry points", profile: contract.Profile{Workflow: "report", CLIArguments: []string{"doctor"}}},
		{name: "embedded NUL", profile: contract.Profile{CLIArguments: []string{"get", "a\x00b"}}},
		{name: "oversize argument", profile: contract.Profile{CLIArguments: []string{"get", strings.Repeat("a", 2049)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := test.profile
			profile.Workdir, profile.TimeoutSeconds = workdir, 30
			err := ValidateProfiles(map[string]contract.Profile{"exact": profile})
			if (err == nil) != test.accepted {
				t.Fatalf("unexpected profile validation: %v", err)
			}
		})
	}
}
