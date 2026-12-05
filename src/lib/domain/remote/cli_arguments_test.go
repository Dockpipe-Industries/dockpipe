package remote

import "testing"

func TestReviewedCLIArgumentsRejectInvalidUTF8(t *testing.T) {
	for _, value := range []string{"\xff", "\xfe"} {
		arguments := []string{"run", value}
		if err := ValidateReviewedCLIArguments(arguments); err == nil {
			t.Fatalf("invalid UTF-8 argument %q was accepted", value)
		}
		if digest := InstalledCLIArgumentsDigest(arguments); digest != "" {
			t.Fatalf("invalid UTF-8 argument %q was hashed as %s", value, digest)
		}
	}

	arguments := []string{"run", "é"}
	if err := ValidateReviewedCLIArguments(arguments); err != nil || InstalledCLIArgumentsDigest(arguments) == "" {
		t.Fatalf("valid UTF-8 was rejected: %v", err)
	}
}
