package application

import "testing"

func TestWorkflowApprovalPolicy(t *testing.T) {
	authenticate, err := workflowApprovalAuthenticator("operator")
	if err != nil || authenticate != nil {
		t.Fatal("default operator authentication changed")
	}
	for _, mode := range []string{"", "auto", "yes", "none"} {
		if _, err := workflowApprovalAuthenticator(mode); err == nil {
			t.Fatal("unexpected mode accepted", mode)
		}
	}
}
