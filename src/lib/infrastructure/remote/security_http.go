package remote

import (
	"encoding/json"
	"errors"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

const operatorResponseHeader = "X-Dockpipe-Operator-Signature"

func (broker *Broker) serveOperator(w http.ResponseWriter, request *http.Request, body []byte, admission operatorAdmission, authorizationError error) {
	if broker.security == nil || admission.nonce == "" || authorizationError != nil {
		http.Error(w, "OS-authenticated remote access is locked or unavailable", http.StatusLocked)
		return
	}
	if err := broker.security.CheckAdmission(admission); err != nil {
		http.Error(w, "invalid, locked or expired remote authority", http.StatusLocked)
		return
	}
	var value any
	var operationError error
	if request.URL.Path == contract.TunnelHealthPath {
		value, operationError = broker.tunnelHealth(request.Context(), body, admission)
	} else if contract.OperatorScope(request.URL.Path) == "remote.network.users" {
		value, operationError = broker.networkUserOperator(request.URL.Path, body, admission)
	} else if request.URL.Path == "/v1/network-catalog" || request.URL.Path == "/v1/network-connect" || request.URL.Path == "/v1/network-pulse" || request.URL.Path == "/v1/network-trust" {
		value, operationError = broker.networkOperator(request.URL.Path, body, admission)
	} else if desktopOperatorPath(request.URL.Path) {
		value, operationError = broker.desktopOperator(request.URL.Path, body, admission)
	} else if terminalPath(request.URL.Path) {
		if request.URL.Path == "/v1/terminal-input" {
			value, operationError = broker.terminalInputAndWait(request.Context(), body, admission)
		} else {
			value, operationError = broker.terminalOperator(request.URL.Path, body, admission)
		}
	} else if featureOperatorPath(request.URL.Path) {
		value, operationError = broker.featureOperator(request.URL.Path, body, admission)
	} else {
		value, operationError = broker.operator(request.URL.Path, body)
	}
	status := http.StatusOK
	payload, err := json.Marshal(value)
	if operationError != nil {
		status = http.StatusConflict
		payload = []byte("remote operation rejected\n")
		if operationError == errAccessDenied {
			payload = []byte(errAccessDenied.Error())
		} else if rejection := terminalEpochRejection(request.URL.Path); rejection != nil && errors.Is(operationError, rejection) {
			payload = []byte(rejection.Error())
		}
		if reason := groupRejection(operationError.Error()); reason != nil {
			payload = []byte(reason.Error())
		}
	} else if err != nil {
		status = http.StatusInternalServerError
		payload = []byte("remote response encoding failed\n")
	}
	signature, err := broker.state.Identity.Sign(machineMessage("operator-response", admission.nonce, request.URL.Path, status, payload))
	if err != nil {
		http.Error(w, "remote response signing failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set(operatorResponseHeader, signature)
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}
