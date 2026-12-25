package remotecmd

import (
	"strings"
	"testing"
)

func TestHostPromptConfiguration(t *testing.T) {
	for _, args := range [][]string{
		{"serve", "--approval-host", "host", "--forward-enroll", "--host-prompt", "both"},
		{"serve", "--approval-host", "host", "--forward-enroll", "--trusted-phone-auth", "--host-prompt", "invalid"},
		{"serve", "--approval-host", "host", "--forward-enroll", "--host-prompt", "on-demand"},
	} {
		if err := Run(args, nil); err == nil || !strings.Contains(err.Error(), "--host-prompt") {
			t.Fatalf("unexpected host prompt validation for %v: %v", args, err)
		}
	}
}
