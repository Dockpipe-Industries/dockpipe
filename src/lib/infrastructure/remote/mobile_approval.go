package remote

import "context"

// MobileApprovalHandler is called only after the broker verifies a current
// scoped session and the client's signed, nonce-bound request. A handler must
// bind both phases to the session, authorize the approved action and bound
// execution time because the call runs under the broker lock.
type MobileApprovalHandler func(ctx context.Context, session, clientKey, path string, body []byte) (any, error)

func (b *Broker) SetMobileApprovalHandler(handler MobileApprovalHandler) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.mobileApprovals = handler
}
