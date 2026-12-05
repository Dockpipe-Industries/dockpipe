package application

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"

	"dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/model/managedenvironment"

	"gopkg.in/yaml.v3"
)

const environmentAccessMatrixUsage = `  dockpipe environment access-matrix --file PATH [--expected-sha256 HASH --edit-file PATH [--copy-name NAME]]
  dockpipe environment access-matrix --name NAME --edit-file PATH [--personal]`

// JSON escaping can expand a value by up to six bytes per source byte. The
// generated definition still has to fit the environment YAML limit.
const maxAccessMatrixEditBytes = 6 * maxEnvironmentDefinitionBytes

type environmentAccessMatrix struct {
	Digest string `json:"sha256"`
	accessMatrixDraft
}

type accessMatrixDraft struct {
	Rules      []remote.AccessRule      `json:"rules"`
	Groups     []remote.AccessGroup     `json:"access_groups"`
	GroupLinks []remote.AccessGroupLink `json:"access_group_links"`
}

func equalAccessGroups(first, second []remote.AccessGroup) bool {
	return slices.EqualFunc(first, second, func(left, right remote.AccessGroup) bool {
		return left.Name == right.Name && slices.Equal(left.Members, right.Members)
	})
}

func editEnvironmentAccessMatrix(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("environment access-matrix", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("file", "", "Access policy definition")
	name := flags.String("name", "", "Name of a new access policy definition")
	expected := flags.String("expected-sha256", "", "Reviewed file hash")
	editPath := flags.String("edit-file", "", "JSON file containing replacement access rules")
	personal := flags.Bool("personal", false, "Save a new policy in the current user's environment definitions")
	copyName := flags.String("copy-name", "", "Name to use when rendering a copy of an existing policy")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(output, environmentAccessMatrixUsage)
		return err
	} else if err != nil {
		return err
	}
	if flags.NArg() != 0 || (*path == "") == (*name == "") {
		return errors.New("choose exactly one access policy with --file or --name")
	}
	if *name != "" {
		if *expected != "" || *editPath == "" || *copyName != "" {
			return errors.New("creating an access policy with --name requires --edit-file")
		}

		return generateAccessMatrix(*name, *editPath, *personal, output)
	}
	if *personal || (*copyName != "" && *editPath == "") {
		return errors.New("--personal requires --name; --copy-name requires editing an existing policy")
	}
	if (*expected == "") != (*editPath == "") {
		return errors.New("editing an existing access policy requires --expected-sha256 and --edit-file")
	}

	data, err := readAccessMatrixFile(*path, maxEnvironmentDefinitionBytes)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	if *expected != "" && *expected != digest {
		return errors.New("the access policy changed; reopen access matrix settings")
	}

	definition, err := decodeEnvironment(data)
	if err != nil {
		return err
	}
	if definition.Kind != managedenvironment.AccessPolicy {
		return errors.New("access matrix settings require an access-policy environment")
	}
	current := *definition.Access
	groups, links := definition.AccessGroups, definition.AccessGroupLinks
	if *editPath == "" {
		return json.NewEncoder(output).Encode(environmentAccessMatrix{Digest: digest, accessMatrixDraft: accessMatrixDraft{
			Rules:      current,
			Groups:     append([]remote.AccessGroup{}, groups...),
			GroupLinks: append([]remote.AccessGroupLink{}, links...),
		}})
	}

	draft, err := readAccessMatrixDraft(*editPath, digest)
	if err != nil {
		return err
	}

	return renderEnvironmentAccessMatrix(data, definition, draft, *copyName, output)
}

func renderEnvironmentAccessMatrix(data []byte, definition managedenvironment.Definition, draft accessMatrixDraft, copyName string, output io.Writer) error {
	current := *definition.Access
	groups, links := definition.AccessGroups, definition.AccessGroupLinks
	definition.Access = &draft.Rules
	if draft.Groups != nil {
		definition.AccessGroups, definition.AccessGroupLinks = draft.Groups, draft.GroupLinks
	}
	renamed := copyName != "" && copyName != definition.Name
	if renamed {
		definition.Name = copyName
	}
	if err := definition.Validate(); err != nil {
		return err
	}
	unchangedGroups := equalAccessGroups(groups, definition.AccessGroups)
	unchangedLinks := slices.Equal(links, definition.AccessGroupLinks)
	if !renamed && slices.EqualFunc(current, draft.Rules, equalAccessMatrixRule) && unchangedGroups && unchangedLinks {
		_, err := output.Write(data)
		return err
	}

	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return err
	}
	if err := replaceAccessMatrixRules(&document, current, draft.Rules); err != nil {
		return err
	}
	if renamed {
		if err := replaceAccessMatrixSection(document.Content[0], "name", definition.Name); err != nil {
			return err
		}
	}
	if !unchangedGroups {
		if err := replaceAccessMatrixSection(document.Content[0], "access_groups", definition.AccessGroups); err != nil {
			return err
		}
	}
	if !unchangedLinks {
		if err := replaceAccessMatrixSection(document.Content[0], "access_group_links", definition.AccessGroupLinks); err != nil {
			return err
		}
	}

	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(&document), encoder.Close()); err != nil {
		return err
	}
	return writeAccessMatrixYAML(output, &encoded, definition)
}

func generateAccessMatrix(name, editPath string, personal bool, output io.Writer) error {
	draft, err := readAccessMatrixDraft(editPath, "")
	if err != nil {
		return err
	}
	definition := managedenvironment.Definition{
		Schema:           managedenvironment.Schema,
		Name:             name,
		Kind:             managedenvironment.AccessPolicy,
		Access:           &draft.Rules,
		AccessGroups:     draft.Groups,
		AccessGroupLinks: draft.GroupLinks,
	}
	if err := definition.Validate(); err != nil {
		return err
	}

	if personal {
		return savePersonalAccessMatrix(definition, output)
	}

	var encoded bytes.Buffer
	if err := writeEnvironment(&encoded, definition); err != nil {
		return err
	}
	return writeAccessMatrixYAML(output, &encoded, definition)
}

func savePersonalAccessMatrix(definition managedenvironment.Definition, output io.Writer) error {
	baseName := definition.Name
	for attempt := 1; attempt <= maxEnvironmentDefinitionEntries; attempt++ {
		if attempt > 1 {
			suffix := "-" + strconv.Itoa(attempt)
			definition.Name = baseName[:min(len(baseName), 64-len(suffix))] + suffix
		}

		var encoded bytes.Buffer
		if err := writeEnvironment(&encoded, definition); err != nil {
			return err
		}
		if err := validateAccessMatrixYAML(encoded.Bytes(), definition); err != nil {
			return err
		}

		path, err := personalEnvironmentPath(definition.Name, true)
		if err != nil {
			return err
		}
		err = saveNewEnvironmentYAML(path, encoded.Bytes())
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}

		return json.NewEncoder(output).Encode(environmentDefinitionEntry{Path: path, Scope: "personal"})
	}

	return errors.New("could not find an unused personal access policy name; use Save As")
}

func readAccessMatrixFile(path string, limit int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("access matrix input must be a regular file")
	}
	if before.Size() > limit {
		return nil, fmt.Errorf("access matrix input exceeds %d KiB", limit>>10)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, errors.New("access matrix input changed while being opened")
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("access matrix input exceeds %d KiB", limit>>10)
	}
	return data, nil
}

func readAccessMatrixDraft(path, expectedDigest string) (accessMatrixDraft, error) {
	data, err := readAccessMatrixFile(path, maxAccessMatrixEditBytes)
	if err != nil {
		return accessMatrixDraft{}, err
	}

	var draft accessMatrixDraft
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var inspection environmentAccessMatrix
		if err := remoteio.Decode(data, &inspection); err != nil {
			return draft, fmt.Errorf("read access policy draft: %w", err)
		}
		if inspection.Digest != "" && expectedDigest != "" && inspection.Digest != expectedDigest {
			return draft, errors.New("the inspected access policy changed; reopen access matrix settings")
		}
		draft = inspection.accessMatrixDraft
		if draft.Groups == nil || draft.GroupLinks == nil {
			return draft, errors.New("an access policy draft requires explicit groups and group links")
		}
	} else if err := remoteio.Decode(data, &draft.Rules); err != nil {
		return draft, fmt.Errorf("read access matrix rules: %w", err)
	}
	if draft.Rules == nil {
		return draft, errors.New("access matrix rules must be an explicit JSON array")
	}
	return draft, nil
}

func replaceAccessMatrixSection(mapping *yaml.Node, name string, value any) error {
	var replacement yaml.Node
	if err := replacement.Encode(value); err != nil {
		return err
	}
	if existing := environmentMappingValue(mapping, name); existing != nil {
		existing.Kind, existing.Tag, existing.Value = replacement.Kind, replacement.Tag, replacement.Value
		existing.Content = replacement.Content
		if len(replacement.Content) == 0 {
			existing.Style |= yaml.FlowStyle
		} else {
			existing.Style &^= yaml.FlowStyle
		}
		return nil
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, &replacement)
	return nil
}

func replaceAccessMatrixRules(document *yaml.Node, current, replacement []remote.AccessRule) error {
	// Inspect the whole document because an access entry may be shared with a
	// different part of the document through a YAML anchor.
	pending := []*yaml.Node{document}
	for len(pending) != 0 {
		node := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if node.Anchor != "" || node.Kind == yaml.AliasNode || node.ShortTag() == "!!merge" {
			return errors.New("YAML anchors, aliases, and merges must be expanded before editing the access matrix")
		}
		pending = append(pending, node.Content...)
	}

	access := environmentMappingValue(document.Content[0], "access")
	if access == nil || access.Kind != yaml.SequenceNode || len(access.Content) != len(current) {
		return errors.New("the access rules must be explicit YAML entries to edit them in the app")
	}

	type existingRule struct {
		rule remote.AccessRule
		node *yaml.Node
	}
	byIdentity := make(map[[2]string]existingRule, len(current))
	for index, rule := range current {
		byIdentity[[2]string{rule.ClientKey, rule.Destination.Node}] = existingRule{rule, access.Content[index]}
	}

	if len(current) == 0 && len(replacement) != 0 {
		access.Style &^= yaml.FlowStyle
	}
	access.Content = make([]*yaml.Node, 0, len(replacement))
	for _, rule := range replacement {
		previous, exists := byIdentity[[2]string{rule.ClientKey, rule.Destination.Node}]
		if exists && equalAccessMatrixRule(previous.rule, rule) {
			access.Content = append(access.Content, previous.node)
			continue
		}

		var node yaml.Node
		if err := node.Encode(rule); err != nil {
			return err
		}
		if exists {
			node.HeadComment = previous.node.HeadComment
			node.LineComment = previous.node.LineComment
			node.FootComment = previous.node.FootComment
			preserveAccessMatrixGrants(previous.node, &node, previous.rule.Grants, rule.Grants)
		}
		access.Content = append(access.Content, &node)
	}
	return nil
}

func preserveAccessMatrixGrants(original, updated *yaml.Node, current, replacement []remote.AccessGrant) {
	currentGrants := environmentMappingValue(original, "grants")
	updatedGrants := environmentMappingValue(updated, "grants")
	if currentGrants == nil || currentGrants.Kind != yaml.SequenceNode || len(currentGrants.Content) != len(current) ||
		updatedGrants == nil || updatedGrants.Kind != yaml.SequenceNode || len(updatedGrants.Content) != len(replacement) {
		return
	}

	for index, grant := range replacement {
		previous := slices.IndexFunc(current, func(candidate remote.AccessGrant) bool {
			return equalAccessMatrixGrant(candidate, grant)
		})
		if previous >= 0 {
			updatedGrants.Content[index] = currentGrants.Content[previous]
		}
	}
}

func equalAccessMatrixRule(first, second remote.AccessRule) bool {
	if (first.User == nil) != (second.User == nil) || first.User != nil && *first.User != *second.User {
		return false
	}

	return first.Source == second.Source && first.ClientTokenHash == second.ClientTokenHash &&
		first.ClientKey == second.ClientKey && first.Destination == second.Destination &&
		slices.EqualFunc(first.Grants, second.Grants, equalAccessMatrixGrant)
}

func equalAccessMatrixGrant(first, second remote.AccessGrant) bool {
	return first.Feature == second.Feature && first.Scope == second.Scope && slices.Equal(first.Roots, second.Roots) &&
		slices.Equal(first.Bundles, second.Bundles) && slices.Equal(first.Profiles, second.Profiles) &&
		slices.Equal(first.Addresses, second.Addresses) && slices.Equal(first.Containers, second.Containers)
}

func writeAccessMatrixYAML(output io.Writer, encoded *bytes.Buffer, expected managedenvironment.Definition) error {
	if err := validateAccessMatrixYAML(encoded.Bytes(), expected); err != nil {
		return err
	}

	_, err := encoded.WriteTo(output)
	return err
}

func validateAccessMatrixYAML(data []byte, expected managedenvironment.Definition) error {
	if len(data) > maxEnvironmentDefinitionBytes {
		return errors.New("updated environment definition exceeds 64 KiB")
	}
	decoded, err := decodeEnvironment(data)
	if err != nil {
		return err
	}
	if decoded.Kind != expected.Kind || decoded.Name != expected.Name ||
		!slices.EqualFunc(*decoded.Access, *expected.Access, equalAccessMatrixRule) ||
		!slices.Equal(decoded.AccessGroupLinks, expected.AccessGroupLinks) ||
		!equalAccessGroups(decoded.AccessGroups, expected.AccessGroups) {
		return errors.New("updated YAML did not preserve the requested access matrix")
	}

	return nil
}
