package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

type workflowIntent struct {
	Push *remote.PushRegistration `json:"push,omitempty"`
	profileIntent
	Proof *remote.BindingProof `json:"proof,omitempty"`
}

type workflowResult struct {
	EnrollmentAvailable bool                     `json:"enrollmentAvailable,omitempty"`
	ComparisonCode      string                   `json:"comparisonCode,omitempty"`
	Challenge           []byte                   `json:"challenge,omitempty"`
	ExpectedKey         string                   `json:"expected_key,omitempty"`
	Review              *remote.BindingReview    `json:"review,omitempty"`
	Digest              string                   `json:"digest,omitempty"`
	Device              string                   `json:"device,omitempty"`
	Choices             []network.WorkflowChoice `json:"choices"`
	History             []network.WorkflowRun    `json:"history"`
	Run                 network.RunDetails       `json:"run"`
	Message             string                   `json:"message"`
}

//export DockpipeMobileWorkflow
func DockpipeMobileWorkflow(data *C.char, size C.int) *C.char {
	var request workflowIntent
	var result workflowResult
	if data == nil || size <= 0 || size > 4096 || remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil {
		result.Message = "invalid workflow request"
	} else {
		result = workflowOperation(request)
	}
	wire, _ := json.Marshal(result)
	return C.CString(string(wire))
}

func workflowOperation(request workflowIntent) workflowResult {
	session, current := queuedMobileSession(request.SessionGeneration)
	if session == nil {
		return workflowResult{Message: "sign in to use remote workflows"}
	}
	if !current {
		return workflowResult{Message: "the network changed before the workflow request started"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var result workflowResult
	var err error
	switch request.Action {
	case "enrollment-available":
		result.EnrollmentAvailable = session.EnrollmentAvailable(ctx)
	case "enrollment-begin":
		result.Challenge, err = session.BeginEnrollment(ctx, request.Proof)
		if err == nil {
			result.ComparisonCode = remote.BindingComparisonCode(result.Challenge)
		}
	case "enrollment-finish":
		err = session.FinishEnrollment(ctx, request.Proof)
	case "approval-push":
		if request.Push == nil {
			return workflowResult{Message: "missing notification registration"}
		}
		err = session.RegisterApprovalPush(ctx, *request.Push)
	case "approval-inbox":
		result.Digest = session.PendingApproval(ctx)
	case "binding-review":
		result.Device = session.BindingReviewerFingerprint()
		result.Review, err = session.BindingReview(ctx)
		if err == nil {
			result.Digest = result.Review.Digest()
		}
	case "binding-challenge":
		review, reviewErr := session.BindingReview(ctx)
		if reviewErr != nil || request.ID != review.Digest() || review.BiometricKey == "" {
			return workflowResult{Message: "review the current request on the enrolled biometric device"}
		}
		result.Challenge, err = review.BindingSigningBytes()
		result.ExpectedKey = review.BiometricKey
	case "binding-approve", "binding-deny":
		err = session.DecideBinding(ctx, request.ID, request.Action == "binding-approve", request.Proof)
	case "catalog":
		result.Choices, err = session.InstalledWorkflows(ctx)
	case "history":
		result.History, err = session.RecentWorkflowRuns(ctx)
	case "run":
		result.Run, err = session.RunInstalledWorkflow(ctx, request.Target, request.Profile)
	case "retry":
		result.Run, err = session.RetryInstalledWorkflow(ctx, request.Target, request.Profile, request.ID)
	case "status":
		result.Run, err = session.RunStatus(ctx, request.ID, request.Machine)
	case "cancel":
		result.Run, err = session.CancelWorkflowRun(ctx, request.ID, request.Machine)
	default:
		err = errors.New("unsupported workflow operation")
	}
	if err != nil {
		result.Message = err.Error()
	}

	return result
}
