package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

const securityIPCBytes = 8192

// Only batch approval requires a fresh console challenge while signing.
func (request SecurityRequest) allowsConsolePrompt() bool {
	switch request.Action {
	case "unlock", "policy", "forward", "host-approval", "local-approve":
		return true
	case "sign":
		return request.Path == contract.BatchApprovePath
	default:
		return false
	}
}

// OperatorAuthority exposes the already configured local authority to the
// owning composition root. Its methods still enforce native authentication.
func (broker *Broker) OperatorAuthority() *SecurityAuthority {
	return broker.security
}

type SecurityRequest struct {
	Permission string                         `json:"permission,omitempty"`
	Forward    *bindingRequest                `json:"forward,omitempty"`
	Action     string                         `json:"action"`
	Audience   string                         `json:"audience,omitempty"`
	Path       string                         `json:"path,omitempty"`
	Digest     string                         `json:"digest,omitempty"`
	Policy     *contract.RemoteSecurityPolicy `json:"policy,omitempty"`
}

type SecurityResponse struct {
	Review    *BindingReview  `json:"review,omitempty"`
	Ticket    string          `json:"ticket,omitempty"`
	ErrorCode string          `json:"error_code,omitempty"`
	Status    *SecurityStatus `json:"status,omitempty"`
	Proof     *SecurityProof  `json:"proof,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// StartOperatorSecurity uses one canonical OS-user socket for every CLI/UI
// client. A second local broker fails closed rather than creating another lock
// owner. The connection root and environment cannot select a weaker authority.
func (broker *Broker) StartOperatorSecurity(ctx context.Context, platform osauth.Platform) (func(), error) {
	directory, err := platform.SecurityDirectory()
	if err != nil {
		return nil, err
	}
	return broker.startOperatorSecurityAt(ctx, platform, directory)
}

func (broker *Broker) startOperatorSecurityAt(ctx context.Context, platform osauth.Platform, directory string) (func(), error) {
	owner, err := operatorSecurityOwner()
	if err != nil {
		return nil, err
	}
	authority, err := newSecurityAuthority(platform, directory, broker.state.Identity.PublicKey, owner)
	if err != nil {
		return nil, err
	}
	unlock, err := lockOperatorSecurity(directory)
	if err != nil {
		return nil, errors.New("another local broker owns the global remote security authority; secondary brokers stay unavailable")
	}
	listener, err := listenOperatorSecurity(directory)
	if err != nil {
		unlock()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	authority.checkLocalBinding = func(job contract.Submission) bool {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		return broker.localBindingTarget(job)
	}
	authority.checkReviewer = func(state *bindingReviewState) bool {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		return broker.bindingReviewerCurrent(state)
	}
	authority.checkTarget = func(submission contract.Submission) bool {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		_, _, err := broker.lookupJob(submission.ID)
		return os.IsNotExist(err) && !broker.poisoned && broker.validateDeliveryTarget(submission) == nil
	}
	broker.security = authority
	authority.Sample(ctx)
	var connections sync.Map
	slots := make(chan struct{}, 8)
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				authority.Sample(ctx)
			}
		}
	}()
	go func() {
		defer workers.Done()
		for {
			// Reserve before accepting: legitimate same-user bursts wait in
			// the transport backlog instead of having accepted
			// connections reset before a fresh proof can be produced. Retain
			// exactly eight accepted workers and their existing deadlines.
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			connection, err := listener.Accept()
			if err != nil {
				<-slots
				return
			}
			peerPID, releasePeer, err := operatorSecurityPeerPID(connection, true)
			if err != nil || peerPID <= 0 {
				_ = connection.Close()
				<-slots
				continue
			}

			connections.Store(connection, true)
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer func() { <-slots }()
				defer connections.Delete(connection)
				defer connection.Close()
				if releasePeer != nil {
					defer releasePeer()
				}
				authority.serveSecurityConnection(ctx, connection, peerPID)
			}()
		}
	}()
	var closeOnce sync.Once
	return func() {
		closeOnce.Do(func() {
			cancel()
			authority.Lock()
			// Shutdown is idempotent; already-closed descriptors need no retry.
			_ = listener.Close()
			connections.Range(func(key, _ any) bool {
				_ = key.(net.Conn).Close()
				return true
			})
			workers.Wait()
			unlock()
		})
	}, nil
}

func (authority *SecurityAuthority) serveSecurityConnection(parent context.Context, connection net.Conn, peerPID int) {
	stopClose := context.AfterFunc(parent, func() {
		// Cancellation discards the exchange; closing is best-effort cleanup.
		_ = connection.Close()
	})
	defer stopClose()
	if err := connection.SetDeadline(time.Now().Add(125 * time.Second)); err != nil {
		return
	}
	reader := bufio.NewReaderSize(connection, securityIPCBytes)
	line, err := reader.ReadSlice('\n')
	if err != nil || len(line) > securityIPCBytes {
		return
	}
	var request SecurityRequest
	err = Decode(line, &request)
	clear(line)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	// A closed client or extra request bytes cancel an in-progress OS dialog.
	go func() { _, _ = reader.ReadByte(); cancel() }()
	if request.Action != "forward-desktop" {
		ctx = bindConsolePrompt(ctx, connection, peerPID)
	}
	response := SecurityResponse{}
	localDecision := request.Action == "local-approve" || request.Action == "local-deny"
	if (request.Action == "host-approval") != (request.Permission != "") {
		err = errAccessDenied
	} else if request.Action != "sign" && (request.Audience != "" || request.Path != "" || localDecision != (request.Digest != "")) {
		err = errors.New("unexpected fields in remote security request")
	} else if (request.Action == "forward" || request.Action == "forward-desktop") != (request.Forward != nil) {
		err = errors.New("unexpected binding request")
	} else if request.Action != "policy" && request.Policy != nil {
		err = errors.New("unexpected security policy")
	} else {
		switch request.Action {
		case "local-review":
			response.Review, err = authority.pendingLocalReview()
		case "local-approve", "local-deny":
			err = authority.decideLocalReview(ctx, peerPID, request.Digest, request.Action == "local-approve")
		case "host-approval":
			err = authority.requestHostApproval(ctx, peerPID, request.Permission)
		case "forward":
			response.Ticket, err = authority.prepareBindings(ctx, peerPID, *request.Forward)
		case "forward-desktop":
			err = authority.forwardFromDesktop(ctx, peerPID, *request.Forward)
		case "revoke-forward":
			authority.mutex.Lock()
			authority.forwardRevision++
			authority.discardBindings()
			authority.mutex.Unlock()
		case "status":
		case "unlock":
			err = authority.Unlock(ctx, peerPID)
		case "lock":
			authority.Lock()
		case "policy":
			if request.Policy == nil {
				err = errors.New("security policy is required")
			} else {
				err = authority.UpdatePolicy(ctx, peerPID, *request.Policy)
			}
		case "sign":
			var proof SecurityProof
			proof, err = authority.signForPeer(ctx, peerPID, request.Audience, request.Path, request.Digest)
			if err == nil {
				response.Proof = &proof
			}
		default:
			err = errors.New("unknown remote security operation")
		}
	}
	if err != nil {
		response.Error = err.Error()
		if errors.Is(err, ErrOperatorLocked) {
			response.ErrorCode = "operator_locked"
		}
		if len(response.Error) > 1024 {
			response.Error = "operating-system security operation failed"
		}
	} else if response.Proof == nil {
		status := authority.Status()
		response.Status = &status
	}
	if err := json.NewEncoder(connection).Encode(response); err == nil {
		finishOperatorSecurityResponse(ctx)
	}
}

func CallSecurity(ctx context.Context, request SecurityRequest) (SecurityResponse, error) {
	platform, err := osauth.New()
	if err != nil {
		return SecurityResponse{}, err
	}
	directory, err := platform.SecurityDirectory()
	if err != nil {
		return SecurityResponse{}, err
	}
	return callSecurityAt(ctx, directory, request)
}

func callSecurityAt(ctx context.Context, directory string, request SecurityRequest) (SecurityResponse, error) {
	var response SecurityResponse
	encoded, err := json.Marshal(request)
	defer clear(encoded)
	if err != nil || len(encoded)+1 > securityIPCBytes {
		return response, errors.New("remote security request is too large")
	}
	connection, err := dialOperatorSecurity(ctx, directory)
	if err != nil {
		return response, errors.New("OS remote authority is unavailable; start the updated local broker service before unlocking")
	}
	defer connection.Close()
	serverPID, releasePeer, err := operatorSecurityPeerPID(connection, false)
	if err != nil {
		return response, errors.New("remote security authority has an invalid OS identity")
	}
	if releasePeer != nil {
		defer releasePeer()
	}
	if err := connection.SetDeadline(time.Now().Add(125 * time.Second)); err != nil {
		return response, err
	}
	stop := context.AfterFunc(ctx, func() {
		// Cancellation already owns the error; closing only interrupts I/O.
		_ = connection.Close()
	})
	defer stop()
	if _, err := connection.Write(append(encoded, '\n')); err != nil {
		return response, err
	}
	data, err := readSecurityReply(ctx, connection, serverPID, request.allowsConsolePrompt())
	if ctx.Err() != nil {
		return response, ctx.Err()
	}
	if err != nil {
		return response, err
	}
	if len(data) > securityIPCBytes {
		return response, errors.New("remote security response is too large")
	}
	if err := Decode(data, &response); err != nil {
		return response, err
	}
	if response.Error != "" {
		if response.ErrorCode == "operator_locked" {
			return response, ErrOperatorLocked
		}
		return response, errors.New(response.Error)
	}
	return response, nil
}
