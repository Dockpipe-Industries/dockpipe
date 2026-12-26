package managedenvironment

import (
	"errors"
	"path"
	"regexp"
	"strings"

	"dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

type ComposeProject struct {
	Secrets *secretenv.Selection     `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Project string                   `yaml:"project" json:"project"`
	Files   []string                 `yaml:"files" json:"files"`
	Worker  *remote.ConnectionMember `yaml:"worker,omitempty" json:"worker,omitempty"`
}

type ComposeService struct {
	Service string `json:"service"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Health  string `json:"health,omitempty"`
}

var composeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var workerFingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (project ComposeProject) Validate() error {
	if !composeName.MatchString(project.Project) || len(project.Files) == 0 {
		return errors.New("compose requires a project name and ordered files")
	}

	seen := make(map[string]bool)
	for _, file := range project.Files {
		// Compose records the ordered paths as a comma-separated label.
		if !path.IsAbs(file) || file == "/" || path.Clean(file) != file || strings.ContainsAny(file, ",\x00\r\n") || seen[file] {
			return errors.New("compose files must be distinct clean absolute Linux paths without commas")
		}
		seen[file] = true
	}

	if project.Secrets != nil {
		if err := project.Secrets.Validate(); err != nil || !ValidName(project.Secrets.Environment) {
			return errors.New("compose requires a named secret environment and explicit binding names")
		}
		for _, key := range project.Secrets.Bindings {
			upper := strings.ToUpper(key)
			if strings.HasPrefix(upper, "COMPOSE_") || strings.HasPrefix(upper, "DOCKER_") {
				return errors.New("compose bindings cannot change engine settings")
			}
		}
	}

	worker := project.Worker
	if worker != nil && (!remote.ValidID(worker.Node) || !workerFingerprint.MatchString(worker.Fingerprint)) {
		return errors.New("compose requires an exact paired worker identity")
	}
	return nil
}
