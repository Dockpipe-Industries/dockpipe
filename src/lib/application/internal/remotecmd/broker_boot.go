package remotecmd

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/user"
	"runtime"
	"strings"

	"dockpipe/src/lib/infrastructure/packageplatform"
	"dockpipe/src/lib/infrastructure/process"
)

// Registration belongs to the OS administrator. Generate the definition as
// the state owner so no broker process needs to run as root or LocalSystem.
func printBrokerBoot(root string, output io.Writer) error {
	if packageplatform.IsFlatpak() {
		return errors.New("boot registration requires a native Dockpipe installation")
	}
	if err := requireLocalBroker(root); err != nil {
		return err
	}
	owner, err := user.Current()
	if err != nil {
		return err
	}
	executable, err := process.Executable()
	if err != nil {
		return err
	}
	definition, err := brokerBootDefinition(runtime.GOOS, owner, executable, root)
	if err != nil {
		return err
	}
	_, err = io.WriteString(output, definition)
	return err
}

func brokerBootDefinition(platform string, owner *user.User, executable, root string) (string, error) {
	if owner.Uid == "0" || owner.Uid == "" || owner.Username == "" {
		return "", errors.New("generate the broker service as its unprivileged owner")
	}
	for _, value := range []string{owner.Username, owner.HomeDir, executable, root} {
		if value == "" || strings.ContainsAny(value, "\r\n\x00") {
			return "", errors.New("invalid broker service account or path")
		}
	}
	switch platform {
	case "linux":
		if strings.Trim(owner.Uid, "0123456789") != "" {
			return "", errors.New("broker needs a numeric user ID")
		}
		arguments := []string{executable, "remote", "serve", "--state", root}
		return systemdService(arguments, "/usr/local/bin:/usr/bin:/bin", owner.Uid), nil
	case "darwin":
		escape := func(value string) string {
			var buffer bytes.Buffer
			_ = xml.EscapeText(&buffer, []byte(value))
			return buffer.String()
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>com.dockpipe.remote.broker</string>
<key>UserName</key><string>%s</string>
<key>ProgramArguments</key><array>
<string>%s</string><string>remote</string><string>serve</string>
<string>--state</string><string>%s</string>
</array>
<key>EnvironmentVariables</key><dict><key>HOME</key><string>%s</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>Umask</key><integer>63</integer>
</dict></plist>
`, escape(owner.Username), escape(executable), escape(root), escape(owner.HomeDir)), nil
	case "windows":
		if strings.ContainsAny(executable+root, "\"") || strings.HasSuffix(root, "\\") {
			return "", errors.New("use a broker state directory without quotes or trailing backslash")
		}
		return fmt.Sprintf("\"%s\" remote broker-service --state \"%s\"\n", executable, root), nil
	default:
		return "", errors.New("unsupported boot service platform")
	}
}
