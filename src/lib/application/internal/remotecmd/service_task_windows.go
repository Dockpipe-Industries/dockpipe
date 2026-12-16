//go:build windows

package remotecmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const windowsTaskNamespace = "http://schemas.microsoft.com/windows/2004/02/mit/task"
const windowsTaskEnabledPath = "/Task/Settings/Enabled"
const windowsTaskOwnerPath = "/Task/Principals/Principal/UserId"
const windowsTaskTriggerUserPath = "/Task/Triggers/LogonTrigger/UserId"
const maxWindowsTaskXML = 32 << 10

var windowsTaskNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func prepareWindowsServiceTask(ctx context.Context, name string, arguments []string, fingerprint string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	owner, err := windowsServiceTaskOwner()
	if err != nil {
		return "", err
	}
	return buildWindowsServiceTask(owner, name, arguments, fingerprint)
}

func windowsServiceTaskOwner() (string, error) {
	sid, err := windowsServiceTaskSID()
	if err != nil {
		return "", err
	}
	return sid.String(), nil
}

func windowsServiceTaskSID() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read Windows remote service owner SID: %w", err)
	}
	return user.User.Sid, nil
}

func buildWindowsServiceTask(owner, name string, arguments []string, fingerprint string) (string, error) {
	if !windowsTaskNamePattern.MatchString(name) {
		return "", errors.New("invalid Windows remote service task name")
	}
	digest, err := hex.DecodeString(fingerprint)
	if err != nil || len(digest) != 32 {
		return "", errors.New("invalid Windows remote service executable fingerprint")
	}
	if len(arguments) < 2 || !filepath.IsAbs(arguments[0]) {
		return "", errors.New("Windows remote service task requires an absolute executable and arguments")
	}

	escaped := make([]string, len(arguments)-1)
	for index, argument := range arguments {
		// The scheduler expands these expressions in Exec actions. The reviewed
		// service invocation must receive the literal executable and state path.
		if strings.Count(argument, "%") > 1 || strings.Contains(argument, "$(") || strings.ContainsAny(argument, "\x00\r\n") {
			return "", errors.New("Windows remote service task argument contains a scheduler substitution or control character")
		}
		if index > 0 {
			escaped[index-1] = windows.EscapeArg(argument)
		}
	}

	escape := func(value string) string {
		var output bytes.Buffer
		_ = xml.EscapeText(&output, []byte(value))
		return output.String()
	}
	definition := fmt.Sprintf(`<Task version="1.3" xmlns="%s">
  <RegistrationInfo>
    <Description>Dockpipe executable sha256: %s</Description>
    <URI>\%s</URI>
  </RegistrationInfo>
  <Triggers>
    <RegistrationTrigger>
      <Enabled>true</Enabled>
      <Repetition>
        <Interval>PT1M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
      <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    </RegistrationTrigger>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <Repetition>
        <Interval>PT5M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
      <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
      <UserId>%s</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Worker">
      <UserId>%s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <UseUnifiedSchedulingEngine>true</UseUnifiedSchedulingEngine>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>3</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Worker">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>`, windowsTaskNamespace, hex.EncodeToString(digest), name, escape(owner), escape(owner),
		escape(arguments[0]), escape(strings.Join(escaped, " ")))
	if len(definition) > maxWindowsTaskXML {
		return "", errors.New("Windows remote service task definition exceeds size limit")
	}
	return definition, nil
}

func readWindowsServiceTask(ctx context.Context, name, expected string) (exists bool, matches bool, err error) {
	if !windowsTaskNamePattern.MatchString(name) {
		return false, false, errors.New("invalid Windows remote service task name")
	}
	response, err := runWindowsTaskScheduler(ctx, windowsTaskRequest{Action: "read", Name: name})
	if err != nil || !response.Exists {
		return false, false, err
	}
	actual, err := windowsTaskSemantics(response.XML)
	if err != nil {
		return true, false, err
	}
	want, err := windowsTaskSemantics(expected)
	if err != nil {
		return true, false, err
	}
	// Disablement is operational state, separate from executable drift.
	if actual[windowsTaskEnabledPath] == "false" {
		delete(actual, windowsTaskEnabledPath)
	}
	matches, err = matchWindowsTaskDefinitions(actual, want, windowsServiceTaskAccount)
	return true, matches, err
}

func activateWindowsServiceTask(ctx context.Context, name, expected string, replace bool) error {
	return changeWindowsServiceTask(ctx, name, expected, windowsTaskChange{replace: replace}, runWindowsTaskScheduler)
}

func updateWindowsWorkerTask(ctx context.Context, name, expected string, pending bool, markPending func() error) (bool, error) {
	updated := false
	change := windowsTaskChange{replace: true, pending: pending, automaticMarkPending: func() error {
		updated = true
		return markPending()
	}}
	err := changeWindowsServiceTask(ctx, name, expected, change, runWindowsTaskScheduler)
	return updated, err
}

type windowsTaskChange struct {
	replace              bool
	pending              bool
	enable               bool
	pendingPath          string
	automaticMarkPending func() error
}

func enableWindowsServiceTask(ctx context.Context, definition serviceDefinition) error {
	change := windowsTaskChange{enable: true}
	if len(definition.args) >= 5 {
		change.pendingPath = filepath.Join(definition.args[4], definition.role+"-service-update.json")
	}
	return changeWindowsServiceTask(ctx, definition.name, definition.content, change, runWindowsTaskScheduler)
}

func changeWindowsServiceTask(ctx context.Context, name, expected string, change windowsTaskChange,
	schedule func(context.Context, windowsTaskRequest) (windowsTaskResponse, error)) (result error) {
	if !windowsTaskNamePattern.MatchString(name) {
		return errors.New("invalid Windows remote service task name")
	}
	owner, err := windowsServiceTaskOwner()
	if err != nil {
		return err
	}
	definition, err := windowsTaskSemantics(expected)
	if err != nil {
		return err
	}
	if definition[windowsTaskOwnerPath] != owner || definition["/Task/RegistrationInfo/URI"] != "\\"+name {
		return errors.New("Windows remote service task definition does not match its current owner or registration name")
	}

	current, err := schedule(ctx, windowsTaskRequest{
		Action: "read", Name: name, InspectInstance: change.automaticMarkPending != nil || change.enable,
	})
	if err != nil {
		return err
	}
	if !current.Exists {
		if change.automaticMarkPending != nil {
			return nil
		}
		if change.enable {
			return errors.New("Windows task is missing; install the service before enabling it")
		}
	}
	if change.enable && current.Exists && !current.Disabled {
		return errors.New("Windows task is already enabled; review its status before restarting or updating it")
	}
	if current.Disabled && !change.enable {
		if change.automaticMarkPending != nil {
			return nil
		}
		return errors.New("Windows task is disabled; use Enable service to resume it")
	}

	var matches bool
	if current.Exists {
		currentDefinition, err := windowsTaskSemantics(current.XML)
		if err != nil {
			return err
		}
		if currentDefinition[windowsTaskEnabledPath] == "false" && !current.Disabled {
			return errors.New("Windows task enablement changed during inspection; retry")
		}
		if currentDefinition[windowsTaskOwnerPath] != owner {
			return errors.New("existing Windows remote service task is not bound to the current owner SID")
		}
		if change.enable {
			if _, _, err := managedWindowsTaskRegistration(name, owner, currentDefinition); err != nil {
				return err
			}
			delete(currentDefinition, windowsTaskEnabledPath)
		}

		matches, err = matchWindowsTaskDefinitions(currentDefinition, definition, windowsServiceTaskAccount)
		if err != nil {
			return err
		}
		if !matches && !change.replace && !change.enable {
			return errors.New("existing Windows remote service task differs; review it before replacement")
		}
		if change.automaticMarkPending != nil {
			if matches && !change.pending {
				return nil
			}
			if change.pending && current.Active {
				return errors.New("a Windows worker is already active after an interrupted update; review its version before restarting it")
			}
			if err := verifyManagedTask(currentDefinition, definition); err != nil {
				return err
			}
			if current.Active && current.Instance == "" {
				return errors.New("the current Windows worker instance could not be identified; review it in Connection settings")
			}
			if err := change.automaticMarkPending(); err != nil {
				return err
			}
			return refreshWindowsWorkerTask(ctx, owner, name, expected, current.XML, current.Instance, schedule)
		}
	}
	previouslyActive := current.Active
	if change.enable && matches && current.Disabled {
		current, err = schedule(ctx, windowsTaskRequest{
			Action: "enable", Name: name, Current: current.XML,
		})
		if err != nil {
			return err
		}
		matches, err = compareWindowsTask(current.XML, expected)
		if !current.Exists || current.Disabled || !matches || err != nil {
			return errors.Join(errors.New("enabled Windows task differs from its reviewed definition"), err)
		}
	}

	armRegistration := !matches || change.replace
	if !matches {
		current, err = schedule(ctx, windowsTaskRequest{
			Action: "register", Name: name, Owner: owner, XML: expected, Current: current.XML, Enable: change.enable,
		})
		if err != nil {
			return err
		}
		matches, err = compareWindowsTask(current.XML, expected)
		if err != nil {
			return err
		}
		if !current.Exists || !matches {
			return errors.New("registered Windows remote service task differs from its expected definition")
		}
	}

	if change.enable {
		// Restore disablement only if the exact task is still idle. A lost
		// response to a successful start must not disable a running worker.
		defer func() {
			if result == nil {
				return
			}
			recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
			defer cancel()
			_, rollbackErr := schedule(recovery, windowsTaskRequest{Action: "disable-idle", Name: name, Current: current.XML})
			result = errors.Join(result, rollbackErr)
		}()
	}

	start := windowsTaskRequest{
		Action: "start", Name: name, Current: current.XML, Restart: change.replace,
	}
	if armRegistration {
		start.ArmRegistration = true
		start.Owner = owner
		start.XML = expected
	}
	started, err := schedule(ctx, start)
	if err != nil {
		return err
	}
	if change.enable && !previouslyActive && change.pendingPath != "" {
		if _, err := os.Lstat(change.pendingPath); err == nil {
			observed, err := schedule(ctx, windowsTaskRequest{Action: "read", Name: name, InspectInstance: true})
			if err != nil {
				return err
			}
			matches, err := compareWindowsTask(observed.XML, expected)
			if err != nil || !matches || !observed.Exists || observed.Disabled || !observed.Active || observed.Instance == "" {
				return errors.Join(errors.New("cannot verify a fresh scheduled instance; update remains pending"), err)
			}
			if armRegistration && (!started.Exists || started.XML != observed.XML) {
				return errors.New("scheduled task changed during activation; update remains pending")
			}
			return os.Remove(change.pendingPath)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if !armRegistration {
		return nil
	}
	if !started.Exists {
		return errors.New("armed Windows remote service task is missing")
	}
	matches, err = compareWindowsTask(started.XML, expected)
	if err != nil {
		return err
	}
	if !matches {
		return errors.New("armed Windows remote service task differs from its expected definition")
	}
	return nil
}

func refreshWindowsWorkerTask(ctx context.Context, owner, name, expected, previous, incumbent string,
	schedule func(context.Context, windowsTaskRequest) (windowsTaskResponse, error)) error {
	// Read back the new XML with its registration trigger suppressed before
	// arming it, and keep any incumbent running until arming succeeds.
	registered, err := schedule(ctx, windowsTaskRequest{
		Action: "register", Name: name, Owner: owner, XML: expected, Current: previous,
	})
	if err != nil {
		return err
	}
	if !registered.Exists {
		return errors.New("registered Windows work service task is missing")
	}
	if matches, err := compareWindowsTask(registered.XML, expected); err != nil || !matches {
		return errors.Join(errors.New("registered Windows work service task differs from its expected definition"), err)
	}

	armed, err := schedule(ctx, windowsTaskRequest{
		Action: "start", Name: name, Owner: owner, XML: expected, Current: registered.XML, ArmRegistration: true,
	})
	if err != nil {
		return err
	}
	if !armed.Exists {
		return errors.New("armed Windows work service task is missing")
	}
	if matches, err := compareWindowsTask(armed.XML, expected); err != nil || !matches {
		return errors.Join(errors.New("armed Windows work service task differs from its expected definition"), err)
	}

	start := windowsTaskRequest{Action: "start", Name: name, Current: armed.XML, StopInstance: incumbent}
	if _, err := schedule(ctx, start); err != nil {
		// A stop may have succeeded even if its reply did not. Demand-start
		// the armed task if it is idle, retaining the original failure if
		// the incumbent could not be confirmed restarted.
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		start.StopInstance = ""
		if _, recoveryErr := schedule(recovery, start); recoveryErr != nil {
			return errors.Join(err, fmt.Errorf("could not recover the armed Windows work service: %w", recoveryErr))
		}
		return err
	}
	return nil
}

type windowsTaskElement struct {
	XMLName    xml.Name
	Attributes []xml.Attr           `xml:",any,attr"`
	Value      string               `xml:",chardata"`
	Children   []windowsTaskElement `xml:",any"`
}

func verifyManagedTask(currentDefinition, definition map[string]string) error {
	fingerprint, present := strings.CutPrefix(currentDefinition[windowsTaskFingerprintPath], windowsTaskFingerprintPrefix)
	digest, decodeErr := hex.DecodeString(fingerprint)
	if !present || decodeErr != nil || len(digest) != 32 {
		return errors.New("existing service has no Dockpipe executable fingerprint; review it in Connection settings")
	}
	currentDefinition[windowsTaskFingerprintPath] = definition[windowsTaskFingerprintPath]
	managed, err := matchWindowsTaskDefinitions(currentDefinition, definition, windowsServiceTaskAccount)
	if err != nil {
		return err
	}
	if !managed {
		return errors.New("service has custom settings or uses a different installation path; review it in Connection settings")
	}
	return nil
}

func uninstallWindowsServiceTask(ctx context.Context, definition serviceDefinition) error {
	current, err := runWindowsTaskScheduler(ctx, windowsTaskRequest{Action: "read", Name: definition.name})
	if err != nil || !current.Exists {
		return err
	}

	actual, err := windowsTaskSemantics(current.XML)
	if err != nil {
		return err
	}
	owner, err := windowsServiceTaskOwner()
	if err != nil {
		return err
	}
	if _, _, err := managedWindowsTaskRegistration(definition.name, owner, actual); err != nil {
		return err
	}

	_, err = runWindowsTaskScheduler(ctx, windowsTaskRequest{
		Action: "uninstall", Name: definition.name, Current: current.XML,
	})
	return err
}

func compareWindowsTask(actual, expected string) (bool, error) {
	found, err := windowsTaskSemantics(actual)
	if err != nil {
		return false, err
	}
	want, err := windowsTaskSemantics(expected)
	if err != nil {
		return false, err
	}
	return matchWindowsTaskDefinitions(found, want, windowsServiceTaskAccount)
}

func windowsServiceTaskAccount() (owner, qualifiedAccount string, err error) {
	sid, err := windowsServiceTaskSID()
	if err != nil {
		return "", "", err
	}
	account, domain, accountType, err := sid.LookupAccount("")
	if err != nil {
		return "", "", fmt.Errorf("resolve current Windows worker account: %w", err)
	}
	if accountType != windows.SidTypeUser || account == "" || domain == "" {
		return "", "", errors.New("current Windows worker SID has no qualified user account")
	}
	return sid.String(), domain + "\\" + account, nil
}

func matchWindowsTaskDefinitions(found, want map[string]string, currentAccount func() (string, string, error)) (bool, error) {
	if maps.Equal(found, want) {
		return true, nil
	}

	// Scheduler can persist the logon trigger as DOMAIN\User while retaining
	// the SID on the principal. Only the current token's own account is an alias.
	triggerUser := found[windowsTaskTriggerUserPath]
	domain, account, qualified := strings.Cut(triggerUser, "\\")
	wantedOwner := want[windowsTaskOwnerPath]
	if !qualified || domain == "" || account == "" || wantedOwner == "" ||
		found[windowsTaskOwnerPath] != wantedOwner || want[windowsTaskTriggerUserPath] != wantedOwner {
		return false, nil
	}

	owner, qualifiedAccount, err := currentAccount()
	if err != nil {
		return false, err
	}
	if owner != wantedOwner || !strings.EqualFold(triggerUser, qualifiedAccount) {
		return false, nil
	}

	canonical := maps.Clone(found)
	canonical[windowsTaskTriggerUserPath] = owner
	return maps.Equal(canonical, want), nil
}

func windowsTaskSemantics(source string) (map[string]string, error) {
	if len(source) == 0 || len(source) > maxWindowsTaskXML {
		return nil, errors.New("invalid Windows remote service task XML size")
	}
	decoder := xml.NewDecoder(strings.NewReader(strings.TrimPrefix(source, "\ufeff")))
	// Task Scheduler returns a Unicode BSTR. Its XML declaration can retain
	// UTF-16 although PowerShell sends it to this process as UTF-8.
	decoder.CharsetReader = windowsTaskXMLCharsetReader
	var root windowsTaskElement
	if err := decoder.Decode(&root); err != nil || root.XMLName != (xml.Name{Space: windowsTaskNamespace, Local: "Task"}) {
		return nil, errors.New("invalid Windows remote service task XML")
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		switch value := token.(type) {
		case xml.Comment:
			continue
		case xml.CharData:
			if strings.TrimSpace(string(value)) == "" {
				continue
			}
		}
		return nil, errors.New("unexpected data after Windows remote service task XML")
	}

	semantics := make(map[string]string)
	seen := make(map[string]bool)
	if err := recordWindowsTaskElement(root, "", semantics, seen); err != nil {
		return nil, err
	}
	return semantics, nil
}

func windowsTaskXMLCharsetReader(charset string, body io.Reader) (io.Reader, error) {
	if strings.EqualFold(charset, "UTF-16") || strings.EqualFold(charset, "UTF-16LE") {
		return body, nil
	}
	return nil, errors.New("unexpected Windows remote service task XML encoding")
}

// Optional values that the scheduler may insert or omit are compared using
// scheduler defaults. Other elements, principals, triggers and actions must
// still match, even when the readback carries the same executable fingerprint.
var windowsTaskDefaults = map[string]string{
	"/Task/Principals/Principal/RunLevel":                             "LeastPrivilege",
	"/Task/Settings/AllowStartOnDemand":                               "true",
	"/Task/Settings/AllowHardTerminate":                               "true",
	"/Task/Settings/MultipleInstancesPolicy":                          "IgnoreNew",
	"/Task/Settings/DisallowStartIfOnBatteries":                       "true",
	"/Task/Settings/StopIfGoingOnBatteries":                           "true",
	"/Task/Settings/StartWhenAvailable":                               "false",
	"/Task/Settings/RunOnlyIfIdle":                                    "false",
	"/Task/Settings/RunOnlyIfNetworkAvailable":                        "false",
	"/Task/Settings/WakeToRun":                                        "false",
	windowsTaskEnabledPath:                                            "true",
	"/Task/Settings/Hidden":                                           "false",
	"/Task/Settings/Priority":                                         "7",
	"/Task/Settings/UseUnifiedSchedulingEngine":                       "false",
	"/Task/Settings/DisallowStartOnRemoteAppSession":                  "false",
	"/Task/Settings/DeleteExpiredTaskAfter":                           "0s",
	"/Task/Triggers/LogonTrigger/Enabled":                             "true",
	"/Task/Triggers/LogonTrigger/Repetition/StopAtDurationEnd":        "false",
	"/Task/Triggers/LogonTrigger/Delay":                               "0s",
	"/Task/Triggers/RegistrationTrigger/Enabled":                      "true",
	"/Task/Triggers/RegistrationTrigger/Repetition/StopAtDurationEnd": "false",
	"/Task/Triggers/RegistrationTrigger/Delay":                        "0s",
}

func recordWindowsTaskElement(element windowsTaskElement, parent string, semantics map[string]string, seen map[string]bool) error {
	key := parent + "/" + element.XMLName.Local
	if element.XMLName.Space != windowsTaskNamespace || strings.Count(key, "/") > 12 {
		return errors.New("Windows remote service task has an unexpected namespace or element depth")
	}
	if seen[key] {
		if key == "/Task/Principals/Principal" || key == windowsTaskOwnerPath {
			return errors.New("Windows remote service task has an ambiguous owner")
		}
		semantics[key+"#multiple"] = "true"
		return nil
	}
	seen[key] = true

	switch key {
	case "/Task/RegistrationInfo/Date", "/Task/RegistrationInfo/Author",
		"/Task/RegistrationInfo/Version", "/Task/RegistrationInfo/Source",
		"/Task/RegistrationInfo/Documentation", "/Task/Principals/Principal/DisplayName":
		return nil
	case "/Task/Settings/IdleSettings":
		// IdleSettings has no effect when RunOnlyIfIdle is false; that setting
		// is still verified separately.
		return nil
	}

	value := strings.TrimSpace(element.Value)
	switch key {
	case "/Task/Actions/Exec/Command":
		value = strings.ToLower(filepath.Clean(value))
	case "/Task/Actions/Exec/Arguments":
		arguments, err := windows.DecomposeCommandLine("dockpipe.exe " + value)
		if err != nil {
			return errors.New("invalid Windows remote service task argument quoting")
		}
		encoded, err := json.Marshal(arguments[1:])
		if err != nil {
			return err
		}
		value = string(encoded)
	case "/Task/Triggers/LogonTrigger/Delay", "/Task/Triggers/LogonTrigger/ExecutionTimeLimit",
		"/Task/Triggers/LogonTrigger/Repetition/Interval", "/Task/Settings/ExecutionTimeLimit",
		"/Task/Triggers/RegistrationTrigger/Delay", "/Task/Triggers/RegistrationTrigger/ExecutionTimeLimit",
		"/Task/Triggers/RegistrationTrigger/Repetition/Interval",
		"/Task/Settings/RestartOnFailure/Interval", "/Task/Settings/DeleteExpiredTaskAfter":
		value = normalizeWindowsTaskDuration(value)
	}
	if defaultValue, known := windowsTaskDefaults[key]; known {
		if defaultValue == "true" || defaultValue == "false" {
			switch value {
			case "1":
				value = "true"
			case "0":
				value = "false"
			}
		}
		if value == defaultValue && len(element.Attributes) == 0 && len(element.Children) == 0 {
			return nil
		}
	}
	semantics[key] = value
	for _, attribute := range element.Attributes {
		if attribute.Name.Local == "xmlns" || attribute.Name.Space == "xmlns" ||
			(key == "/Task" && attribute.Name == (xml.Name{Local: "version"})) {
			continue
		}
		semantics[key+"/@"+attribute.Name.Space+":"+attribute.Name.Local] = attribute.Value
	}
	for _, child := range element.Children {
		if err := recordWindowsTaskElement(child, key, semantics, seen); err != nil {
			return err
		}
	}
	return nil
}

func normalizeWindowsTaskDuration(duration string) string {
	if tail, ok := strings.CutPrefix(duration, "PT"); ok {
		if value, err := time.ParseDuration(strings.ToLower(tail)); err == nil {
			return value.String()
		}
	}
	return duration
}

type windowsTaskRequest struct {
	Action          string `json:"action"`
	Name            string `json:"name"`
	Owner           string `json:"owner,omitempty"`
	XML             string `json:"xml,omitempty"`
	Current         string `json:"current,omitempty"`
	Enable          bool   `json:"enable,omitempty"`
	Restart         bool   `json:"restart,omitempty"`
	ArmRegistration bool   `json:"arm_registration,omitempty"`
	InspectInstance bool   `json:"inspect_instance,omitempty"`
	StopInstance    string `json:"stop_instance,omitempty"`
}

type windowsTaskResponse struct {
	Exists   bool                     `json:"exists"`
	Disabled bool                     `json:"disabled"`
	Tasks    []windowsTaskObservation `json:"tasks,omitempty"`
	Active   bool                     `json:"active"`
	Instance string                   `json:"instance,omitempty"`
	XML      string                   `json:"xml,omitempty"`
	Error    string                   `json:"error,omitempty"`
}

func runWindowsTaskScheduler(ctx context.Context, request windowsTaskRequest) (windowsTaskResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var response windowsTaskResponse
	if err := ctx.Err(); err != nil {
		return response, err
	}
	requestJSON, err := json.Marshal(request)
	if err != nil {
		return response, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return response, fmt.Errorf("find system Windows PowerShell: %w", err)
	}
	executable := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	encoded := make([]byte, 0, len(windowsTaskSchedulerScript)*2)
	for _, unit := range utf16.Encode([]rune(windowsTaskSchedulerScript)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}

	command := exec.CommandContext(ctx, executable, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	command.Stdin = bytes.NewReader(requestJSON)
	command.WaitDelay = 2 * time.Second
	output, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return response, ctx.Err()
		}
		return response, fmt.Errorf("run Windows Task Scheduler operation %s: %w", request.Action, err)
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return response, fmt.Errorf("invalid Windows Task Scheduler %s response", request.Action)
	}
	if response.Error != "" {
		return response, fmt.Errorf("Windows Task Scheduler %s: %s", request.Action, response.Error)
	}
	return response, nil
}

const windowsTaskSchedulerScript = windowsTaskInventoryScript + `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)

function Get-LocalTask($folder, $name) {
    try {
        return $folder.GetTask($name)
    } catch {
        for ($exception = $_.Exception; $null -ne $exception; $exception = $exception.InnerException) {
            if (('{0:X8}' -f $exception.HResult) -eq '80070002') {
                return $null
            }
        }
        throw
    }
}

function Find-WorkerInstance($task, $instanceId) {
    foreach ($instance in $task.GetInstances(0)) {
        if ([string]$instance.InstanceGuid -eq $instanceId) {
            return $instance
        }
    }
    return $null
}

function Test-TaskActive($task) {
    return $task.State -in 2,4 -or $task.GetInstances(0).Count -gt 0
}

function Read-TaskXML($task) {
    if ($null -eq $task) {
        return ''
    }
    $xml = [string]$task.Xml
    if ($xml.Length -eq 0 -or [Text.Encoding]::UTF8.GetByteCount($xml) -gt 32768) {
        throw [InvalidOperationException]::new('task XML exceeds its readback bound')
    }
    return $xml
}

try {
    $request = [Console]::In.ReadToEnd() | ConvertFrom-Json
    $service = New-Object -ComObject 'Schedule.Service'
    $service.Connect()
    $folder = $service.GetFolder('\')
    $task = $null
    $current = ''
    if ($request.action -ne 'discover') {
        $task = Get-LocalTask $folder $request.name
        $current = Read-TaskXML $task
    }
    switch -Exact ($request.action) {
        'discover' {
            $reply = @{tasks = @(Read-DockpipeTasks $folder)}
        }
        'read' {
            $active = $null -ne $task -and (Test-TaskActive $task)
            $instanceId = ''
            if ($active -and $request.inspect_instance) {
                $instances = $task.GetInstances(0)
                if ($instances.Count -eq 1) {
                    foreach ($instance in $instances) {
                        $instanceId = [string]$instance.InstanceGuid
                    }
                }
            }
            $reply = @{exists = $null -ne $task; disabled = $null -ne $task -and -not $task.Enabled; active = $active; instance = $instanceId; xml = $current}
        }
        'enable' {
            if ($null -eq $task -or $current -cne [string]$request.current) {
                $reply = @{error = 'task changed before enabling; inspect it and retry'}
                break
            }
            $task.Enabled = $true
            $task = Get-LocalTask $folder $request.name
            $reply = @{exists = $null -ne $task; disabled = $null -ne $task -and -not $task.Enabled; xml = (Read-TaskXML $task)}
        }
        'disable-idle' {
            if ($null -eq $task -or $current -cne [string]$request.current -or (Test-TaskActive $task)) {
                $reply = @{error = 'task changed or active after startup attempt; refresh service status'}
                break
            }
            $task.Enabled = $false
            $reply = @{exists = $true; disabled = $true}
        }
        'uninstall' {
            if ($null -eq $task -or $current -cne [string]$request.current) {
                $reply = @{error = 'task changed before removal; inspect it and retry'}
                break
            }
            $task.Enabled = $false
            $current = Read-TaskXML $task
            if (Test-TaskActive $task) {
                $task.Stop(0)
                for ($attempt = 0; $attempt -lt 25 -and (Test-TaskActive $task); $attempt++) {
                    Start-Sleep -Milliseconds 80
                }
            }
            $task = Get-LocalTask $folder $request.name
            if ($null -eq $task) {
                $reply = @{exists = $false}
                break
            }
            if ($task.Enabled -or (Test-TaskActive $task) -or (Read-TaskXML $task) -cne $current) {
                $reply = @{error = 'task is running or changed during removal'}
                break
            }
            try {
                $folder.DeleteTask($request.name, 0)
            } catch {
                $reply = @{error = 'cannot delete scheduled task; task remains disabled'}
                break
            }
            $reply = @{exists = $false}
        }
        'register' {
            if ($current -cne [string]$request.current) {
                $reply = @{error = 'task changed during registration; inspect it and retry'}
                break
            }
            if ($null -ne $task -and -not $task.Enabled -and -not $request.enable) {
                $reply = @{error = 'task is disabled; use Enable service to resume it'}
                break
            }
            # TASK_CREATE or TASK_UPDATE, never implicit create-or-update.
            $flags = if ($null -eq $task) { 2 } else { 4 }
            # 3 = TASK_LOGON_INTERACTIVE_TOKEN. No stored password.
            $null = $folder.RegisterTask($request.name, $request.xml, ($flags -bor 32), $request.owner, $null, 3, $null)
            $task = Get-LocalTask $folder $request.name
            $reply = @{exists = $null -ne $task; xml = (Read-TaskXML $task)}
        }
        'start' {
            if ($null -eq $task -or $current -cne [string]$request.current) {
                $reply = @{error = 'task changed before start; inspect it and retry'}
                break
            }
            if (-not $task.Enabled) {
                $reply = @{error = 'task is disabled; use Enable service to resume it'}
                break
            }
            if ($request.restart -and $task.State -in 2,4) {
                $task.Stop(0)
                for ($attempt = 0; $attempt -lt 25 -and $task.State -in 2,4; $attempt++) {
                    Start-Sleep -Milliseconds 80
                }
                if ($task.State -in 2,4) {
                    $reply = @{error = 'existing task did not stop for replacement'}
                    break
                }
            }
            if ($request.arm_registration) {
                # Arm recurring activation only after the suppressed registration
                # passed Go's semantic readback and its exact XML still matches.
                if ((Read-TaskXML $task) -cne [string]$request.current) {
                    $reply = @{error = 'task changed before arming; inspect it and retry'}
                    break
                }
                $task = $folder.RegisterTask($request.name, $request.xml, 4, $request.owner, $null, 3, $null)
                $reply = @{exists = $null -ne $task; xml = (Read-TaskXML $task)}
                break
            }
            if ($request.stop_instance) {
                $incumbent = Find-WorkerInstance $task $request.stop_instance
                if ($null -ne $incumbent) {
                    $incumbent.Stop()
                    for ($attempt = 0; $attempt -lt 25; $attempt++) {
                        $incumbent = Find-WorkerInstance $task $request.stop_instance
                        if ($null -eq $incumbent) { break }
                        Start-Sleep -Milliseconds 80
                    }
                    if ($null -ne (Find-WorkerInstance $task $request.stop_instance)) {
                        $reply = @{error = 'previous worker instance did not stop for replacement'}
                        break
                    }
                }
            }
            # A demand start is idempotent for an existing queued/running task.
            if ($task.State -notin 2,4) {
                $null = $task.Run($null)
            }
            $reply = @{exists = $true}
        }
        default { $reply = @{error = 'invalid scheduler operation'} }
    }
} catch {
    $exception = $_.Exception
    while ($null -ne $exception.InnerException) { $exception = $exception.InnerException }
    $reply = @{error = ('scheduler operation failed (HRESULT 0x{0:X8})' -f $exception.HResult)}
}
[Console]::WriteLine(($reply | ConvertTo-Json -Compress -Depth 4))
`
