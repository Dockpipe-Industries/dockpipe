package remote

const SubmissionFencePath = "/v1/submission-fence"

type SubmissionFenceResult struct {
	Fenced bool `json:"fenced"`
}
