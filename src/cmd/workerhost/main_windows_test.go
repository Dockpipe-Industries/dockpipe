package main

import "testing"

func TestServiceCommandFromArguments(t *testing.T) {
	base := []string{"--cli", `C:\Dockpipe\dockpipe.exe`, "--state", `C:\Dockpipe State`}
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"worker compatibility", base, "worker"},
		{"broker", append(base, "--role", "broker"), "serve"},
		{"unknown role", append(base, "--role", "serve"), ""},
		{"missing role", append(base, "--role"), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, valid := serviceCommandFromArguments(test.args)
			if got != test.want || valid != (test.want != "") {
				t.Fatalf("service command = (%q, %t), want %q", got, valid, test.want)
			}
		})
	}
}
