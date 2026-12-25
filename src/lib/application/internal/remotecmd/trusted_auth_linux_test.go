package remotecmd

import (
	"os"
	"os/user"
	"testing"
)

func TestUserPAMContext(t *testing.T) {
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PAM_USER", account.Username)
	t.Setenv("PAM_SERVICE", "dockpipe-user")
	t.Setenv("PAM_TYPE", "auth")
	t.Setenv("PAM_RHOST", "")
	if os.Getuid() == 0 {
		if validateUserPAM() == nil {
			t.Fatal("accepted a privileged account")
		}
		return
	}

	if err := validateUserPAM(); err != nil {
		t.Fatal(err)
	}

	for field, value := range map[string]string{
		"PAM_USER":    account.Username + "-other",
		"PAM_SERVICE": "other",
		"PAM_TYPE":    "account",
		"PAM_RHOST":   "other.example",
	} {
		t.Run(field, func(t *testing.T) {
			t.Setenv(field, value)
			if validateUserPAM() == nil {
				t.Fatal("unexpected PAM context accepted")
			}
		})
	}
}
