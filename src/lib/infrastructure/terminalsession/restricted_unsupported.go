//go:build !linux || (!amd64 && !arm64)

package terminalsession

import "context"

func RestrictedProvider(context.Context, RestrictedProfile) (ProviderFactory, error) {
	return nil, ErrRestrictedUnavailable
}
