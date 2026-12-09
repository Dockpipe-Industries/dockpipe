package remotecmd

import (
	"regexp"
	"strings"
)

var workerServiceFingerprint = regexp.MustCompile(`(?m)^(?:# |<!-- )Dockpipe executable sha256: ([0-9a-f]{64})(?: -->)?$`)
var launchAgentEnvironment = regexp.MustCompile(`(?m)^<key>EnvironmentVariables</key><dict><key>PATH</key><string>([^<]*)</string></dict>$`)
var systemdWorkerEnvironment = regexp.MustCompile(`(?m)^Environment="PATH=(?:[^"\\\r\n]|\\.)*"$`)
var openRCWorkerEnvironment = regexp.MustCompile(`(?m)^        --umask 077 --env 'PATH=(?:[^']|'"'"')*' --stdout `)

// Only the executable fingerprint changes in an automatic update. Keep the
// installed PATH and require the rest of the registration to match Dockpipe's
// definition, including its installation and pairing paths.
func refreshWorkerServiceDefinition(previous, current string) (string, bool) {
	if previous == current {
		return current, true
	}

	oldFingerprint := workerServiceFingerprint.FindStringSubmatch(previous)
	newFingerprint := workerServiceFingerprint.FindStringSubmatch(current)
	if oldFingerprint == nil || newFingerprint == nil {
		return "", false
	}
	for _, environment := range []*regexp.Regexp{launchAgentEnvironment, systemdWorkerEnvironment, openRCWorkerEnvironment} {
		oldLine := environment.FindString(previous)
		newLine := environment.FindString(current)
		if oldLine != "" && newLine != "" {
			current = strings.Replace(current, newLine, oldLine, 1)
		}
	}

	updated := strings.ReplaceAll(previous, oldFingerprint[1], newFingerprint[1])
	if updated != current {
		return "", false
	}
	return updated, true
}
