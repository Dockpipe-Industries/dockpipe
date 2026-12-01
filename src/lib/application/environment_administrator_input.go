package application

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"slices"

	"dockpipe/src/lib/model/managedenvironment"

	"gopkg.in/yaml.v3"
)

const administratorInputGrant = "desktop.administrator-input"

type desktopAccessRule struct {
	Index       int    `json:"index"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ClientKey   string `json:"client_key"`
	Enabled     bool   `json:"enabled"`
}

func editEnvironmentAdministratorInput(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("environment administrator-input", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("file", "", "Access policy definition")
	ruleIndex := flags.Int("rule", -1, "Rule index from inspection")
	expected := flags.String("expected-sha256", "", "Reviewed file hash")
	setting := flags.String("setting", "", "allow or deny")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *path == "" || flags.NArg() != 0 {
		return errors.New("choose one access policy with --file")
	}

	info, err := os.Lstat(*path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("the access policy must be a regular file")
	}
	file, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxEnvironmentDefinitionBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxEnvironmentDefinitionBytes {
		return errors.New("environment definition exceeds 64 KiB")
	}
	definition, err := decodeEnvironment(data)
	if err != nil {
		return err
	}
	if definition.Kind != managedenvironment.AccessPolicy || definition.Access == nil {
		return errors.New("administrator input settings require an access-policy environment")
	}

	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	rules := []desktopAccessRule{}
	for index, rule := range *definition.Access {
		view, control, administrator := false, false, false
		for _, grant := range rule.Grants {
			switch grant.Feature {
			case "desktop.view":
				view = true
			case "desktop.control":
				control = true
			case administratorInputGrant:
				administrator = true
			}
		}
		if view && control {
			rules = append(rules, desktopAccessRule{
				Index:       index,
				Source:      rule.Source.Node,
				Destination: rule.Destination.Node,
				ClientKey:   rule.ClientKey,
				Enabled:     administrator,
			})
		}
	}
	if *setting == "" && *ruleIndex == -1 && *expected == "" {
		return json.NewEncoder(output).Encode(struct {
			Digest string              `json:"sha256"`
			Rules  []desktopAccessRule `json:"rules"`
		}{Digest: digest, Rules: rules})
	}
	if *expected != digest {
		return errors.New("the access policy changed; reopen administrator access settings")
	}
	if *setting != "allow" && *setting != "deny" {
		return errors.New("administrator input setting must be allow or deny")
	}
	index := slices.IndexFunc(rules, func(rule desktopAccessRule) bool { return rule.Index == *ruleIndex })
	if index < 0 {
		return errors.New("choose an existing rule with desktop view and control")
	}
	if rules[index].Enabled == (*setting == "allow") {
		_, err := output.Write(data)
		return err
	}
	return writeEnvironmentAdministratorInput(output, data, *ruleIndex, *setting == "allow")
}

func writeEnvironmentAdministratorInput(output io.Writer, data []byte, index int, allow bool) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return err
	}
	access := environmentMappingValue(document.Content[0], "access")
	if access == nil || access.Kind != yaml.SequenceNode || index >= len(access.Content) {
		return errors.New("the access rules must be explicit YAML entries to edit them in the app")
	}
	grants := environmentMappingValue(access.Content[index], "grants")
	if grants == nil || grants.Kind != yaml.SequenceNode || grants.Anchor != "" {
		return errors.New("the edited grant list must be explicit and unshared")
	}
	if allow {
		var grant yaml.Node
		if err := grant.Encode(map[string]string{"feature": administratorInputGrant}); err != nil {
			return err
		}
		grants.Content = append(grants.Content, &grant)
	} else {
		index := slices.IndexFunc(grants.Content, func(grant *yaml.Node) bool {
			feature := environmentMappingValue(grant, "feature")
			return feature != nil && feature.Value == administratorInputGrant
		})
		if index < 0 {
			return errors.New("the administrator grant must be explicit to edit it in the app")
		}
		grants.Content = slices.Delete(grants.Content, index, index+1)
	}

	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(&document), encoder.Close()); err != nil {
		return err
	}
	if encoded.Len() > maxEnvironmentDefinitionBytes {
		return errors.New("updated environment definition exceeds 64 KiB")
	}
	if _, err := decodeEnvironment(encoded.Bytes()); err != nil {
		return err
	}
	_, err := encoded.WriteTo(output)
	return err
}

func environmentMappingValue(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode || node.Anchor != "" {
		return nil
	}
	for index := 0; index < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}
	return nil
}
