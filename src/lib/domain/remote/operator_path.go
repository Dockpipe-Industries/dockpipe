package remote

type OperatorPath string

const (
	NetworkCatalogPath OperatorPath = "/v1/network-catalog"
	NetworkConnectPath OperatorPath = "/v1/network-connect"
	NetworkPulsePath   OperatorPath = "/v1/network-pulse"
	NetworkTrustPath   OperatorPath = "/v1/network-trust"

	DesktopCatalogPath OperatorPath = "/v1/desktop-catalog"
	DesktopStatusPath  OperatorPath = "/v1/desktop-status"

	DesktopOpenPath   OperatorPath = "/v1/desktop-open"
	DesktopPulsePath  OperatorPath = "/v1/desktop-pulse"
	DesktopSignalPath OperatorPath = "/v1/desktop-signal"
	DesktopClosePath  OperatorPath = "/v1/desktop-close"

	GroupListPath          OperatorPath = "/v1/group-list"
	GroupPreviewPath       OperatorPath = "/v1/group-preview"
	EdgeStatusPath         OperatorPath = "/v1/edge-status"
	NodesPath              OperatorPath = "/v1/nodes"
	GuestStatusPath        OperatorPath = "/v1/guest-status"
	JobsPath               OperatorPath = "/v1/jobs"
	JobPath                OperatorPath = "/v1/job"
	JobLogPath             OperatorPath = "/v1/job-log"
	ObservePath            OperatorPath = "/v1/observe"
	PairingsPath           OperatorPath = "/v1/pairings"
	FeaturesCatalogPath    OperatorPath = "/v1/features-catalog"
	FeaturesReadSubmitPath OperatorPath = "/v1/features-read-submit"
	FeaturesReadStatusPath OperatorPath = "/v1/features-read-status"
	TerminalReadPath       OperatorPath = "/v1/terminal-read"

	SubmitPath              OperatorPath = "/v1/submit"
	CancelPath              OperatorPath = "/v1/cancel"
	FeaturesWriteSubmitPath OperatorPath = "/v1/features-write-submit"
	FeaturesWriteStatusPath OperatorPath = "/v1/features-write-status"
	FeaturesCancelPath      OperatorPath = "/v1/features-cancel"
	FeaturesReconcilePath   OperatorPath = "/v1/features-reconcile"
	TerminalOpenPath        OperatorPath = "/v1/terminal-open"
	TerminalPulsePath       OperatorPath = "/v1/terminal-pulse"
	TerminalInputPath       OperatorPath = "/v1/terminal-input"
	TerminalResizePath      OperatorPath = "/v1/terminal-resize"
	TerminalClosePath       OperatorPath = "/v1/terminal-close"
	TerminalReleasePath     OperatorPath = "/v1/terminal-release"

	AccessPolicyPreviewPath OperatorPath = "/v1/access-policy-preview"
	AccessPolicyApplyPath   OperatorPath = "/v1/access-policy-apply"
	AccessPolicyStatusPath  OperatorPath = "/v1/access-policy-status"
	GroupSavePath           OperatorPath = "/v1/group-save"
	RevokePath              OperatorPath = "/v1/revoke"
	RemovePath              OperatorPath = "/v1/remove"
	EdgePlanPath            OperatorPath = "/v1/edge-plan"
	EdgeActivatePath        OperatorPath = "/v1/edge-activate"

	PairingOpenPath      OperatorPath = "/v1/pairing-open"
	PairingClosePath     OperatorPath = "/v1/pairing-close"
	ApproveBeginPath     OperatorPath = "/v1/approve-begin"
	ApprovePath          OperatorPath = "/v1/approve"
	DenyPath             OperatorPath = "/v1/deny"
	GuestGrantPath       OperatorPath = "/v1/guest-grant"
	GuestGrantRevokePath OperatorPath = "/v1/guest-grant-revoke"
)

// Scope accepts only exact operator paths. Unknown and worker paths have no scope.
func (path OperatorPath) Scope() OperationScope {
	switch path {
	case NetworkCatalogPath, NetworkConnectPath, NetworkPulsePath, NetworkTrustPath:
		return NetworkSessionScope
	case DesktopAdministratorGrantPath, DesktopAdministratorRelayTicketPath,
		DesktopAdministratorApprovalPath:
		return DesktopAdministratorInputScope
	case DesktopCatalogPath, DesktopStatusPath:
		return DesktopViewScope
	case DesktopRelayTicketPath, DesktopOpenPath, DesktopPulsePath, DesktopSignalPath,
		DesktopClosePath:
		return DesktopSessionScope
	case GroupListPath, GroupPreviewPath, EdgeStatusPath, TunnelHealthPath, NodesPath,
		GuestStatusPath, JobsPath, JobPath, JobLogPath, ObservePath, PairingsPath,
		JobInterruptionInspectPath, FeaturesCatalogPath, FeaturesReadSubmitPath,
		FeaturesReadStatusPath, TerminalReadPath:
		return ReadScope
	case SubmitPath, CancelPath, SubmissionFencePath, JobInterruptionAcknowledgePath,
		FeaturesWriteSubmitPath, FeaturesWriteStatusPath, FeaturesCancelPath,
		FeaturesReconcilePath, TerminalOpenPath, TerminalPulsePath, TerminalInputPath,
		TerminalResizePath, TerminalClosePath, TerminalReleasePath:
		return ExecuteScope
	case NetworkUsersPath, NetworkUserSetPath, NetworkUserRemovePath, NetworkUserKeysPath,
		NetworkUserBindPath, NetworkUserChangeBeginPath, NetworkUserChangeFinishPath:
		return NetworkUsersScope
	case BatchApprovePath, BatchRevokePath, AccessPolicyPreviewPath, AccessPolicyApplyPath, AccessPolicyStatusPath, GroupSavePath,
		RevokePath, RemovePath, EdgePlanPath, EdgeActivatePath, TunnelPlanPath,
		TunnelRecoverPath:
		return ManageScope
	case PairingOpenPath, PairingClosePath, ApproveBeginPath, ApprovePath, DenyPath,
		GuestGrantPath, GuestGrantRevokePath:
		return PairScope
	default:
		return NoOperatorScope
	}
}
