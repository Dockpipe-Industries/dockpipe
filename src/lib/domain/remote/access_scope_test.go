package remote

import (
	"strings"
	"testing"
)

func TestAccessScopeRequiresExplicitAllOrNonemptyLimit(t *testing.T) {
	for _, feature := range []string{"files.read", "git.publish", "terminal.container", "containers.read", "containers.control", "browser.connect", "workflows.run"} {
		t.Run(feature, func(t *testing.T) {
			if !(AccessGrant{Feature: feature, Scope: "all"}).valid() {
				t.Fatal("explicit all was rejected")
			}
			if (AccessGrant{Feature: feature, Scope: "limit"}).valid() {
				t.Fatal("empty limit was accepted")
			}
		})
	}
	for _, feature := range []string{"containers.read", "containers.control"} {
		if (AccessGrant{Feature: feature}).valid() ||
			(AccessGrant{Feature: feature, Containers: []string{strings.Repeat("a", 64)}}).valid() {
			t.Errorf("%s accepted an implicit scope", feature)
		}
	}

	if (AccessGrant{Feature: "files.read", Scope: "all", Roots: []string{"project"}}).valid() {
		t.Fatal("all and a limited selection were accepted together")
	}
	if (AccessGrant{Feature: "terminal.host", Scope: "all"}).valid() {
		t.Fatal("added a broad host terminal without a confinement contract")
	}
	workflows := AccessGrant{Feature: "workflows.run", Scope: "all"}
	if !workflows.AllowsWorkflow(Submission{Profile: "lint"}) ||
		workflows.AllowsWorkflow(Submission{Profile: "lint", BundleHash: strings.Repeat("a", 64)}) {
		t.Fatal("all published workflows changed the separate bundle permission")
	}
}

func TestBrowserScopeMatchesHostnameBoundariesAndExactPort(t *testing.T) {
	grant := AccessGrant{Feature: "browser.connect", Scope: "limit", Addresses: []string{"*.example.test:443", "127.0.0.1:8080", "Docs.Local:8443", "[2001:db8::1]:8443"}}
	if !grant.valid() {
		t.Fatal("valid browser wildcard was rejected")
	}
	for _, address := range []string{"app.example.test:443", "web.dev.Example.Test:443", "127.0.0.1:8080", "docs.LOCAL:8443", "[2001:0DB8:0:0:0:0:0:1]:8443"} {
		if !grant.AllowsAddress(address) {
			t.Errorf("denied %s", address)
		}
	}
	for _, address := range []string{"example.test:443", "notexample.test:443", "app.example.test:80", "app.example.test.attacker.test:443", "*.example.test:443", "[2001:db8::1]:443", "[2001:db8::2]:8443"} {
		if grant.AllowsAddress(address) {
			t.Errorf("allowed %s", address)
		}
	}
	for _, pattern := range []string{"*:443", "*.127.0.0.1:443", "web.*.example.test:443", "*.example.test:*"} {
		if validAccessAddress(pattern) {
			t.Errorf("accepted invalid pattern %s", pattern)
		}
	}
}
