package remotecmd

import (
	"encoding/xml"
	"os/user"
	"strings"
	"testing"
)

func TestBrokerBootDefinitions(t *testing.T) {
	owner := &user.User{Uid: "1010", Username: "operator", HomeDir: "/Users/Operator & Team"}
	for _, test := range []struct {
		platform   string
		executable string
		root       string
		required   []string
	}{
		{
			platform:   "linux",
			executable: "/usr/bin/dockpipe",
			root:       "/srv/100% $STATE",
			required: []string{
				"User=1010\n",
				"WantedBy=multi-user.target",
				"Restart=on-failure",
				`"/usr/bin/dockpipe" "remote" "serve" "--state" "/srv/100%% $$STATE"`,
			},
		},
		{
			platform:   "darwin",
			executable: "/Applications/Dockpipe App/dockpipe",
			root:       "/Users/Operator & Team/remote",
			required: []string{
				"<key>UserName</key><string>operator</string>",
				"<key>RunAtLoad</key><true/>",
				"<key>KeepAlive</key><true/>",
				"<string>/Users/Operator &amp; Team/remote</string>",
				"<string>serve</string>",
			},
		},
		{
			platform:   "windows",
			executable: `C:\Program Files\Dockpipe\dockpipe.exe`,
			root:       `C:\Private state`,
			required: []string{
				`"C:\Program Files\Dockpipe\dockpipe.exe" remote broker-service --state "C:\Private state"`,
			},
		},
	} {
		t.Run(test.platform, func(t *testing.T) {
			definition, err := brokerBootDefinition(test.platform, owner, test.executable, test.root)
			if err != nil {
				t.Fatal(err)
			}
			for _, required := range test.required {
				if !strings.Contains(definition, required) {
					t.Errorf("missing %q in %s", required, definition)
				}
			}
			if test.platform == "darwin" {
				if err := xml.Unmarshal([]byte(definition), new(struct{})); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestBrokerBootRejectsUnsafeDefinitions(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		owner := &user.User{Uid: "0", Username: "root", HomeDir: "/root"}
		if _, err := brokerBootDefinition(platform, owner, "/bin/dockpipe", "/private"); err == nil {
			t.Fatal("accepted root")
		}
		owner.Uid = "501"
		owner.Username = "operator"
		if _, err := brokerBootDefinition(platform, owner, "/bin/dockpipe", "/private\nother"); err == nil {
			t.Fatal("accepted line break")
		}
	}
}
