package remote

type OperationScope string

const (
	NoOperatorScope                OperationScope = ""
	NetworkSessionScope            OperationScope = "remote.network.session"
	DesktopAdministratorInputScope OperationScope = "remote.desktop.administrator-input"
	DesktopViewScope               OperationScope = "remote.desktop.view"
	DesktopSessionScope            OperationScope = "remote.desktop.session"
	ReadScope                      OperationScope = "remote.read"
	ExecuteScope                   OperationScope = "remote.execute"
	NetworkUsersScope              OperationScope = "remote.network.users"
	ManageScope                    OperationScope = "remote.manage"
	PairScope                      OperationScope = "remote.pair"
)

// OperatorScope preserves the string API for existing clients.
func OperatorScope(path string) string {
	return string(OperatorPath(path).Scope())
}
