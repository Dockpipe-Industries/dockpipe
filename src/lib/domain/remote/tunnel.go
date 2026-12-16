package remote

const (
	TunnelHealthPath  = "/v1/tunnel-health"
	TunnelPlanPath    = "/v1/tunnel-plan"
	TunnelRecoverPath = "/v1/tunnel-recover"
)

type TunnelHealth struct {
	Connector    string `json:"connector"`
	Public       string `json:"public"`
	LastVerified string `json:"last_verified"`
	Failure      string `json:"failure"`
	LiveWorkers  int    `json:"live_workers"`
	CanRecover   bool   `json:"can_recover"`
}

type TunnelRecoveryPlan struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

type TunnelRecoveryApproval struct {
	ID string `json:"id"`
}
