package remote

import (
	"context"
	"errors"
	"net/http"
)

func ViewError(err error) error {
	if errors.Is(err, ErrMachineAdmissionRejected) {
		return errors.New("the network rejected this session. Sign in again")
	}
	if IsAccessDenied(err) {
		return errors.New("the network denied access. Check your session and feature grants")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the machine took too long to respond")
	}
	var status *HTTPError
	if errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("the network denied access. Check your session and feature grants")
		case http.StatusConflict:
			return errors.New("the machine or its permissions changed. Reload the machine list")
		}
	}
	return errors.New("could not load remote data. Check your connection and try again")
}
