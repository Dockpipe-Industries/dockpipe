package remote

import (
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/json"
	"maps"
	"slices"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

const bindingPath = "/v1/worker-bindings"

type bindingClaim struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Key     []byte `json:"key"`
}

type bindingPayload struct {
	Environment string
	Values      map[string]string
}

func bindingContext(job contract.Job) []byte {
	data, _ := json.Marshal([]any{bindingPath, job.Submission, job.Session})
	return data
}

// releaseBindings runs only inside signed machine admission, under the broker
// mutex. The worker signs its ephemeral public key with the assignment claim.
// Consume the handoff even if the encrypted response is lost in transit.
func (b *Broker) releaseBindings(ctx context.Context,
	node string,
	enrollment Enrollment,
	raw []byte) ([]byte, error) {
	var claim bindingClaim
	if Decode(raw, &claim) != nil || b.security == nil {
		return nil, errBindingDenied
	}
	job, err := contract.Queue(b.state.Jobs).Assigned(claim.ID, node, claim.Session)
	if err != nil || job.Status != "running" || job.RequestedBy != "" || job.CancelRequested ||
		job.BindingGrant == "" || b.validateDeliveryTarget(job.Submission) != nil {
		return nil, errBindingDenied
	}
	key, err := hpke.DHKEM(ecdh.X25519()).NewPublicKey(claim.Key)
	if err != nil {
		return nil, errBindingDenied
	}

	a := b.security
	if !a.pendingBindings(job.Submission) {
		return nil, errBindingDenied
	}

	// Native lock queries can block. Recheck the caller, assignment and grants
	// after reacquiring the broker lock, before consuming the one-use handoff.
	b.sampleBindingAuthority(ctx, a)
	current, err := contract.Queue(b.state.Jobs).Assigned(claim.ID, node, claim.Session)
	if ctx.Err() != nil || b.poisoned || b.security != a || b.state.Nodes[node] != enrollment ||
		!b.enrollmentActive(enrollment, time.Now()) || err != nil || current.Submission != job.Submission ||
		current.Status != "running" || current.CancelRequested || current.RequestedBy != "" ||
		b.validateDeliveryTarget(current.Submission) != nil {
		return nil, errBindingDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !a.bindingReady(job.Submission) || !b.bindingReviewerCurrent(a.forward.review) {
		return nil, errBindingDenied
	}
	if a.forward.local && !b.localBindingTarget(job.Submission) {
		return nil, errBindingDenied
	}
	sealed, err := hpke.Seal(key, hpke.HKDFSHA256(), hpke.AES256GCM(), bindingContext(job), a.forward.payload)
	if err != nil {
		return nil, errBindingDenied
	}
	a.consumeHandoff()
	return sealed, nil
}

// sampleBindingAuthority temporarily releases the caller's broker lock.
func (b *Broker) sampleBindingAuthority(ctx context.Context, authority *SecurityAuthority) {
	b.mutex.Unlock()
	defer b.mutex.Lock()
	authority.Sample(ctx)
}

// receiveBindings never retries a claim. The existing signed client checks
// the paired broker signature and fresh challenge before decryption.
func receiveBindings(ctx context.Context, client *Client, job contract.Job) (map[string]string, error) {
	if client.Identity == nil || job.BindingGrant == "" {
		return nil, errBindingDenied
	}
	key, err := hpke.DHKEM(ecdh.X25519()).GenerateKey()
	if err != nil {
		return nil, errBindingDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	claim := bindingClaim{ID: job.ID, Session: job.Session, Key: key.PublicKey().Bytes()}
	var sealed []byte
	if err := client.Call(ctx, bindingPath, claim, &sealed); err != nil || len(sealed) > securityIPCBytes+128 {
		return nil, errBindingDenied
	}
	data, err := hpke.Open(key, hpke.HKDFSHA256(), hpke.AES256GCM(), bindingContext(job), sealed)
	if err != nil {
		return nil, errBindingDenied
	}
	defer clear(data)

	var payload bindingPayload
	if Decode(data, &payload) != nil || ctx.Err() != nil {
		return nil, errBindingDenied
	}
	selection := secretenv.Selection{Environment: payload.Environment, Bindings: slices.Collect(maps.Keys(payload.Values))}
	if job.BindingGrant != BindingGrant(job.Submission, selection) {
		return nil, errBindingDenied
	}
	return payload.Values, nil
}
