package remote

import "strings"

// GuestGrantRequest defaults to disposable workers. PersistentNode names the
// only guest that may retain its enrollment beyond the preparation window.
type GuestGrantRequest struct {
	Host            string `json:"host"`
	Run             string `json:"run"`
	Guests          int    `json:"guests"`
	LifetimeSeconds int    `json:"lifetime_seconds"`
	PersistentNode  string `json:"persistent_node,omitempty"`
}

func ValidPersistentGuest(run, node string, guests int) bool {
	if node == "" {
		return true
	}

	suffix, matches := strings.CutPrefix(node, run+"-")
	return guests == 1 && ValidID(node) && matches && suffix != ""
}
