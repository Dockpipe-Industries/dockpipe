package main

import (
	"testing"

	"dockpipe/src/dockpipe-mobile/network"
)

func TestTerminalRejectsOperationsFromAnotherPane(t *testing.T) {
	session := &network.Session{}
	active := &network.MobileTerminal{}
	connection.session = session
	mobileTerminal.handle = active
	mobileTerminal.session = session
	mobileTerminal.owner = "active-pane"
	t.Cleanup(func() {
		connection.session = nil
		mobileTerminal.handle, mobileTerminal.session, mobileTerminal.owner = nil, nil, ""
	})

	for _, action := range []string{"poll", "input", "resize", "close"} {
		result := terminalOperation(t.Context(), terminalIntent{Action: action, Owner: "stale-pane"})
		if result.State != "closed" || result.Active || result.Waiting || len(result.Data) != 0 {
			t.Fatalf("%s returned active terminal state to another pane: %+v", action, result)
		}
		if mobileTerminal.handle != active || mobileTerminal.owner != "active-pane" {
			t.Fatalf("%s altered the current terminal", action)
		}
	}
}
