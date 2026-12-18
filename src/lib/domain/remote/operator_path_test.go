package remote

import "testing"

func TestGuestOperatorScopes(t *testing.T) {
	for _, test := range []struct {
		path  string
		scope OperationScope
	}{
		{"/v1/guest-status", ReadScope},
		{"/v1/guest-grant", PairScope},
		{"/v1/guest-grant-revoke", PairScope},
		{"/v1/guest-release", NoOperatorScope},
		{"/v1/guest-enroll", NoOperatorScope},
		{"/v1/guest-status/", NoOperatorScope},
		{"/v1/guest-unknown", NoOperatorScope},
	} {
		if got := OperatorPath(test.path).Scope(); got != test.scope {
			t.Errorf("scope for %q = %q, want %q", test.path, got, test.scope)
		}
	}
}
