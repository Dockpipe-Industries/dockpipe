//go:build linux && (amd64 || arm64)

package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Invoke libpam only through pam_start_confdir. The CLI is compiled with a
// private IPC directory and cannot contact the desktop's running broker.
func isolatedUserPAM(t *testing.T, ctx context.Context, probe, cli, account string) *exec.Cmd {
	t.Helper()
	if !filepath.IsAbs(probe) || !filepath.IsAbs(cli) || strings.ContainsAny(cli, " \t\r\n#\\") {
		t.Fatal("expected absolute probe and PAM-safe client paths")
	}
	directory := privateTestDirectory(t)
	service := "auth required pam_exec.so quiet " + cli + " remote request-approval --permission pam-user\n" +
		"account required " + account + "\n"
	if err := os.WriteFile(filepath.Join(directory, "dockpipe-user"), []byte(service), 0600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(ctx, probe, directory, "--user-auth")
	cmd.Dir = directory
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	return cmd
}

func TestTrustedUserPAM(t *testing.T) {
	probe := os.Getenv("DOCKPIPE_TEST_USER_PAM_PROBE")
	if probe == "" {
		t.Skip("requires the Linux PAM testnet probe")
	}
	f, phone, key := trustedFixture(t)
	cli := buildBindingSender(t, f.directory)
	for _, scenario := range []string{"phone", "deny", "account denied", "local"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			account := "pam_localuser.so"
			if scenario == "account denied" {
				account = "pam_deny.so"
			}

			cmd := isolatedUserPAM(t, ctx, probe, cli, account)
			result := make(chan error, 1)
			go func() { result <- cmd.Run() }()

			review := waitHostRequest(t, ctx, phone, result)
			if review.Host == nil || review.Host.Permission != "pam-user" {
				t.Fatal("incorrect PAM operation")
			}
			decision := BindingDecision{Digest: review.Digest(), Decision: "approve"}
			if scenario == "local" {
				if _, err := f.sender.securityCall(ctx, SecurityRequest{Action: "local-approve", Digest: decision.Digest}); err != nil {
					t.Fatal(err)
				}
			} else {
				if scenario == "deny" {
					decision.Decision = "deny"
				} else {
					decision.Proof = signFixtureReview(t, key, review)
				}
				if err := phone.Call(ctx, BindingDecisionPath, decision, nil); err != nil {
					t.Fatal(err)
				}
			}

			want := scenario == "phone" || scenario == "local"
			if err := <-result; (err == nil) != want || ctx.Err() != nil {
				t.Fatal("unexpected PAM outcome", err)
			}
		})
	}
}
