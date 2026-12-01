//go:build windows

package remotecmd

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBootWorkerRejectsFilteredAdministrator(t *testing.T) {
	token := windows.GetCurrentProcessToken()
	if token.IsElevated() {
		t.Skip("requires a filtered administrator token")
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}

	for _, group := range groups.AllGroups() {
		if !group.Sid.Equals(administrators) || group.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY == 0 {
			continue
		}
		if err := requireStandardWindowsServiceAccount(); err == nil || !strings.Contains(err.Error(), "without administrator privileges") {
			t.Fatalf("the service must refuse a filtered administrator token: %v", err)
		}
		return
	}
	t.Skip("the Windows account has no deny-only Administrators group")
}
