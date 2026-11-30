//go:build linux || darwin

package remote

// The terminal and feature workers are separate processes. Serialize the entire
// receipt snapshot with atomic publication, including its private staging file.
// Keep the lock outside the enumerated store so every unexpected entry remains
// an error. Closing the descriptor releases ownership after a worker crash.
func lockContainerTerminalStore(root string) (func(), error) {
	return lockPrivateBrokerFile(root, "container-terminals.lock")
}
