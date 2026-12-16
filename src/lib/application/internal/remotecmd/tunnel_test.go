package remotecmd

import (
	"strings"
	"testing"
)

func TestTunnelRecoveryRequiresExplicitChoiceBeforeAuthority(t *testing.T) {
	root := privateConnectionDirectory(t)
	for _, args := range [][]string{
		{},
		{"--approve", "invalid"},
		{"--dry-run", "--approve", strings.Repeat("a", 64)},
	} {
		command := append([]string{"tunnel-recover", "--auth", "never", "--state", root}, args...)
		if err := Run(command, nil); err == nil || !strings.Contains(err.Error(), "approval") && !strings.Contains(err.Error(), "--approve") {
			t.Fatal("missing or ambiguous approval reached operator access", args, err)
		}
	}
}
