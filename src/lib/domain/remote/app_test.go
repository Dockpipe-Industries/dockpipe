package remote

import (
	"strings"
	"testing"
)

func TestAppPresentationValidation(t *testing.T) {
	for _, input := range []struct {
		name string
		app  AppPresentation
		ok   bool
	}{
		{"background", AppPresentation{Title: "Queue worker", Kind: AppKindBackground}, true},
		{"desktop", AppPresentation{Title: "Remote editor", Kind: AppKindDesktop}, true},
		{"web", AppPresentation{Title: "Dashboard", Kind: AppKindWeb, URL: "https://host.example.test:8443/app"}, true},
		{"web on LAN", AppPresentation{Title: "Dashboard", Kind: AppKindWeb, URL: "http://[fd00::1]:8080/app"}, true},
		{"missing title", AppPresentation{Kind: AppKindDesktop}, false},
		{"title too long", AppPresentation{Title: strings.Repeat("x", maxAppTitle+1), Kind: AppKindDesktop}, false},
		{"title control", AppPresentation{Title: "Bad\nTitle", Kind: AppKindDesktop}, false},
		{"url on desktop", AppPresentation{Title: "App", Kind: AppKindDesktop, URL: "https://host.example.test"}, false},
		{"unknown kind", AppPresentation{Title: "App", Kind: "script"}, false},
		{"web URL required", AppPresentation{Title: "App", Kind: AppKindWeb}, false},
		{"unsafe scheme", AppPresentation{Title: "App", Kind: AppKindWeb, URL: "file:///home/user"}, false},
		{"credentials", AppPresentation{Title: "App", Kind: AppKindWeb, URL: "https://user:pass@host.example.test"}, false},
		{"query", AppPresentation{Title: "App", Kind: AppKindWeb, URL: "https://host.example.test/?"}, false},
		{"fragment", AppPresentation{Title: "App", Kind: AppKindWeb, URL: "https://host.example.test/#"}, false},
		{"oversized URL", AppPresentation{Title: "App", Kind: AppKindWeb, URL: "https://host.example.test/" + strings.Repeat("x", maxAppURL)}, false},
	} {
		t.Run(input.name, func(t *testing.T) {
			if err := input.app.Validate(); (err == nil) != input.ok {
				t.Fatalf("Validate() = %v, expected validity %v", err, input.ok)
			}
		})
	}
}

func TestCapturedAppSubmissionDisallowsBundleRoot(t *testing.T) {
	submission := Submission{
		ID: "job", Node: "worker", Profile: "editor",
		Target: FeatureTarget{Node: "worker", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)},
	}
	if err := submission.Validate(); err != nil {
		t.Fatal(err)
	}
	submission.Root = "project"
	if err := submission.Validate(); err == nil {
		t.Fatal("installed app accepted a delivery bundle root")
	}
}
