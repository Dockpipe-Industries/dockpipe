package remotecmd

import (
	"errors"
	"os"
	"os/user"
	"strconv"
	"testing"
)

func TestUserPAMContext(t *testing.T) {
	t.Setenv("PAM_SERVICE", "dockpipe-user")
	t.Setenv("PAM_TYPE", "auth")
	t.Setenv("PAM_RHOST", "")
	t.Setenv("PAM_USER", "unverified")

	if os.Getuid() == 0 {
		if validateUserPAM() == nil {
			t.Fatal("accepted a privileged account")
		}
		return
	}

	// A container can run as a numeric UID with no account database entry.
	// A claimed PAM username must not authenticate that UID.
	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	var unknown user.UnknownUserIdError
	if errors.As(err, &unknown) {
		if validateUserPAM() == nil {
			t.Fatal("accepted a PAM username for an unmapped UID")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PAM_USER", account.Username)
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
