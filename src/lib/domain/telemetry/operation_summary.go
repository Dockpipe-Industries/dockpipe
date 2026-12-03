package telemetry

// OperationSummary is an allowlist for the live inspector. Free-form messages,
// errors and ID maps can contain execution output and are intentionally absent.
type OperationSummary struct {
	Timestamp  string `json:"ts"`
	Unit       string `json:"unit"`
	Status     string `json:"status"`
	DurationMS *int64 `json:"duration_ms,omitempty"`
}
