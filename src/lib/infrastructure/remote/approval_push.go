package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const ApprovalPushPath = "/v1/approval-push"

type PushRegistration struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
}

type approvalPushConfig struct {
	APNSTopic      string `json:"apns_topic"`
	APNSBearerFile string `json:"apns_bearer_file"`
	APNSSandbox    bool   `json:"apns_sandbox"`
	FCMProject     string `json:"fcm_project"`
	FCMBearerFile  string `json:"fcm_bearer_file"`
}

var pushTopic = regexp.MustCompile("^[A-Za-z0-9.-]{1,255}$")
var pushProject = regexp.MustCompile("^[a-z][a-z0-9-]{4,28}[a-z0-9]$")
var appleToken = regexp.MustCompile("^(?:[a-f0-9]{2}){16,128}$")
var firebaseToken = regexp.MustCompile("^[a-zA-Z0-9:_-]{16,768}$")

func (config approvalPushConfig) accepts(registration PushRegistration) bool {
	switch registration.Provider {
	case "apns":
		return config.APNSTopic != "" && appleToken.MatchString(registration.Token)
	case "fcm":
		return config.FCMProject != "" && firebaseToken.MatchString(registration.Token)
	}
	return false
}

// Registered routes live only in the scoped session. Never put a provider
// token into network policy, logs, status output or persisted enrollment.
func (b *Broker) registerPush(session string, raw []byte) (any, error) {
	record, ok := b.scopedSessions[session]
	var registration PushRegistration
	if !ok || b.push == nil || Decode(raw, &registration) != nil ||
		registration != (PushRegistration{}) && !b.push.accepts(registration) {
		return nil, errAccessDenied
	}
	if record.push != registration {
		record.push = registration
		record.lastPush = ""
		b.scopedSessions[session] = record
	}
	return struct{}{}, nil
}

func (b *Broker) StartApprovalPush(ctx context.Context, path string) error {
	var config approvalPushConfig
	if !filepath.IsAbs(path) || readPrivateBounded(path, &config, 4096) != nil ||
		config.APNSTopic == "" && config.FCMProject == "" ||
		config.APNSTopic != "" && (!pushTopic.MatchString(config.APNSTopic) || !filepath.IsAbs(config.APNSBearerFile)) ||
		config.FCMProject != "" && (!pushProject.MatchString(config.FCMProject) || !filepath.IsAbs(config.FCMBearerFile)) {
		return errors.New("invalid private approval push configuration")
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.push != nil {
		return errAccessDenied
	}
	b.push = &config
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for ctx.Err() == nil {
					registration, hint, ok := b.nextPush()
					if !ok {
						break
					}
					config.deliver(ctx, client, registration, hint)
				}
			}
		}
	}()
	return nil
}

// A background lock destroys the bearer session. Only delivery metadata
// survives. No operation accepts a route as an authenticated session.
type SessionLock struct {
	KeepAlerts bool `json:"keep_alerts,omitempty"`
}

type lockedAlertRoute struct {
	record     scopedSessionRecord
	revocation string
	until      time.Time
}

func (b *Broker) rememberLockedRoute(session string, record scopedSessionRecord) {
	if b.push == nil || record.push.Token == "" {
		return
	}
	if b.lockedAlerts == nil {
		b.lockedAlerts = make(map[string]lockedAlertRoute)
	}
	for key, route := range b.lockedAlerts {
		if !b.routeCurrent(route) {
			delete(b.lockedAlerts, key)
		}
	}
	b.lockedAlerts[record.key] = lockedAlertRoute{
		record:     record,
		revocation: session,
		until:      time.Now().Add(namedSessionLifetime),
	}
}

func (b *Broker) routeCurrent(route lockedAlertRoute) bool {
	return time.Now().Before(route.until) && b.scopedSessionCurrent(route.record)
}

// Called under the broker lock. A locked phone can only be notified for
// its explicit biometric pin. Opening and deciding require a new login.
func (b *Broker) lockedHint(record scopedSessionRecord) ApprovalHint {
	a := b.security
	if a == nil {
		return ApprovalHint{}
	}
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.expireBindings()
	if a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return ApprovalHint{}
	}
	state := a.hostReview
	if state == nil && a.forward != nil {
		state = a.forward.review
	}
	if state == nil || state.finished || state.session != "" || state.delegated ||
		state.review.BiometricKey == "" || state.review.Device != remoteidentity.Fingerprint(record.key) ||
		!a.now().Before(state.review.Expires) {
		return ApprovalHint{}
	}
	if host := state.review.Host; host != nil && (!b.accessEnrollment(host.Host) ||
		record.source.Node == host.Host.Node || record.source.Fingerprint == host.Host.Fingerprint) {
		return ApprovalHint{}
	}
	return ApprovalHint{Digest: state.review.Digest(), Expires: state.review.Expires}
}

// Reuse signed inbox authorization at dispatch time. Reserve one attempt
// per session and request. Never perform provider I/O under either lock.
func (b *Broker) nextPush() (PushRegistration, ApprovalHint, bool) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	for session, record := range b.scopedSessions {
		if record.push.Token == "" || !b.scopedSessionCurrent(record) {
			continue
		}
		result, err := b.bindingDecision(session, record.key, ApprovalInboxPath, []byte("{}"))
		hint, ok := result.(ApprovalHint)
		if err != nil || !ok || hint.Digest == record.lastPush {
			continue
		}
		record.lastPush = hint.Digest
		b.scopedSessions[session] = record
		return record.push, hint, true
	}
	for key, route := range b.lockedAlerts {
		if !b.routeCurrent(route) {
			delete(b.lockedAlerts, key)
			continue
		}
		hint := b.lockedHint(route.record)
		if hint.Digest == "" || hint.Digest == route.record.lastPush {
			continue
		}
		route.record.lastPush = hint.Digest
		b.lockedAlerts[key] = route
		return route.record.push, hint, true
	}
	return PushRegistration{}, ApprovalHint{}, false
}

func (config approvalPushConfig) deliver(ctx context.Context, client *http.Client, registration PushRegistration, hint ApprovalHint) bool {
	ttl := int(time.Until(hint.Expires).Seconds())
	if ttl <= 0 || !validMachineNonce(hint.Digest) || !config.accepts(registration) {
		return false
	}
	const title = "Dockpipe access request"
	var url, path string
	var payload any
	if registration.Provider == "apns" {
		host := "api.push.apple.com"
		if config.APNSSandbox {
			host = "api.sandbox.push.apple.com"
		}
		url = "https://" + host + "/3/device/" + registration.Token
		path = config.APNSBearerFile
		payload = map[string]any{"aps": map[string]string{"alert": title, "sound": "default"}, "approval": hint.Digest}
	} else {
		url = "https://fcm.googleapis.com/v1/projects/" + config.FCMProject + "/messages:send"
		path = config.FCMBearerFile
		payload = map[string]any{"message": map[string]any{
			"token":        registration.Token,
			"notification": map[string]string{"title": title},
			"data":         map[string]string{"approval": hint.Digest},
			"android":      map[string]string{"ttl": strconv.Itoa(ttl) + "s", "priority": "high"},
		}}
	}

	bearer, err := readPrivateData(path, 8192)
	if err != nil || len(bytes.TrimSpace(bearer)) == 0 {
		return false
	}
	defer clear(bearer)
	data, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	defer clear(data)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(bearer)))
	request.Header.Set("Content-Type", "application/json")
	if registration.Provider == "apns" {
		request.Header.Set("apns-topic", config.APNSTopic)
		request.Header.Set("apns-push-type", "alert")
		request.Header.Set("apns-expiration", strconv.FormatInt(hint.Expires.Unix(), 10))
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK
}
