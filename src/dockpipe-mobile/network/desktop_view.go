package network

import (
	"context"
	"errors"

	"dockpipe/src/lib/infrastructure/desktopviewer"
)

type MobileDesktopTarget = desktopviewer.Target
type MobileDesktopStatus = desktopviewer.Status
type MobileDesktop = desktopviewer.Viewer
type MobileDesktopInput = desktopviewer.Input
type DesktopFrame = desktopviewer.Frame

func (session *Session) MobileDesktopTargets(ctx context.Context) ([]MobileDesktopTarget, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}
	targets, err := desktopviewer.Targets(ctx, session.client)
	if err != nil {
		return nil, viewError(err)
	}
	return targets, nil
}

func (session *Session) StartMobileDesktop(ctx context.Context, target MobileDesktopTarget) (*MobileDesktop, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}
	return desktopviewer.Start(ctx, session.client, target, "view", session.expiresAt)
}

func (session *Session) StartMobileDesktopControl(ctx context.Context, target MobileDesktopTarget) (*MobileDesktop, error) {
	if !target.Input {
		return nil, errors.New("this desktop does not grant input control")
	}
	if session.expired() {
		return nil, ErrSessionExpired
	}
	return desktopviewer.Start(ctx, session.client, target, "control", session.expiresAt)
}
