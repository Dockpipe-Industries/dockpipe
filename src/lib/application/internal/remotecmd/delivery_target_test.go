package remotecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapturedDeliveryFlagsFailBeforeStateOrSourceAccess(t *testing.T) {
	for _, arguments := range [][]string{
		{"nodes", "--expected-fingerprint", strings.Repeat("a", 64), "--expected-generation", strings.Repeat("b", 64)},
		{"submit", "--node", "worker", "--workflow-file", "missing.yml", "--expected-fingerprint", strings.Repeat("a", 64)},
		{"submit", "--node", "worker", "--profile", "build", "--expected-fingerprint", strings.Repeat("a", 64), "--expected-generation", strings.Repeat("b", 64)},
		{"submit", "--node", "worker", "--workflow-file", "missing.yml", "--expected-root", "project"},
	} {
		state := filepath.Join(t.TempDir(), "uninitialized")
		arguments = append(arguments, "--state", state, "--auth", "never")
		if err := Run(arguments, nil); err == nil || !strings.Contains(err.Error(), "captured target flags") {
			t.Fatalf("accepted incomplete/unrelated target selection %v: %v", arguments, err)
		}
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Fatal("invalid captured target touched remote state", err)
		}
	}
}

func TestConnectionGroupFlagsRequireWorkflowAndReviewedTarget(t *testing.T) {
	for _, arguments := range [][]string{
		{"nodes", "--group", "prod"},
		{"submit", "--profile", "profile", "--group", "prod"},
		{"submit", "--group-member", "green", "--workflow-file", "missing.yml"},
		{"submit", "--group", "prod", "--node", "green", "--workflow-file", "missing.yml"},
		{"submit", "--group", "prod", "--workflow-file", "missing.yml", "--expected-digest", strings.Repeat("c", 64)},
	} {
		err := Run(arguments, nil)
		if err == nil || !strings.Contains(err.Error(), "group") {
			t.Fatalf("invalid group selection reached delivery: %v %v", arguments, err)
		}
	}
}
