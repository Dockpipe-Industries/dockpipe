package remote

type GuestEnrollmentRequest struct {
	GuestEnrollment
	Proof string `json:"proof"`
}
