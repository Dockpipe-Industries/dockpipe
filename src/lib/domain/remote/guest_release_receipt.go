package remote

type GuestReleaseReceipt struct {
	Grant    string   `json:"grant"`
	Removed  []string `json:"removed"`
	Retained []string `json:"retained"`
}
