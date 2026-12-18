package remote

// GuestEnrollment contains only public material. The guest keeps its token and key.
type GuestEnrollment struct {
	Grant      string `json:"grant"`
	Node       string `json:"node"`
	PublicKey  string `json:"public_key"`
	TokenHash  string `json:"token_hash"`
	Persistent bool   `json:"persistent,omitempty"`
}

func (request GuestEnrollment) ProofMessage(brokerKey string) []byte {
	context := "dockpipe.guest-enrollment.v1"
	if request.Persistent {
		context = "dockpipe.persistent-guest-enrollment.v1"
	}

	return []byte(context + "\n" + brokerKey + "\n" + request.Grant +
		"\n" + request.Node + "\n" + request.PublicKey + "\n" + request.TokenHash)
}
