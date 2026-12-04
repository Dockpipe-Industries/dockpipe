package application

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestMCPCLIParityCoversDispatcherAndReferencesActiveTools(t *testing.T) {
	const directory = "../../../docs/runtime/"
	crosswalk, err := os.ReadFile(directory + "mcp-cli-parity.md")
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := os.ReadFile(directory + "mcp-parity.md")
	if err != nil {
		t.Fatal(err)
	}
	familyRows := regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|")
	documented := make(map[string]bool)
	for _, row := range familyRows.FindAllStringSubmatch(string(crosswalk), -1) {
		family := row[1]
		if documented[family] {
			t.Errorf("duplicate CLI parity row for %s", family)
		}
		documented[family] = true
	}
	for _, family := range dispatcherCommands(t) {
		if !documented[family] {
			t.Errorf("CLI dispatcher family %s has no parity row", family)
		}
		delete(documented, family)
	}
	for family := range documented {
		t.Errorf("CLI parity row %s does not match a dispatcher family", family)
	}

	routes := string(inventory)
	toolNames := regexp.MustCompile("`(dockpipe\\.[a-z0-9._]+)`")
	for _, reference := range toolNames.FindAllStringSubmatch(string(crosswalk), -1) {
		if !strings.Contains(routes, "| `"+reference[1]+"` |") {
			t.Errorf("CLI parity crosswalk references undocumented MCP tool %s", reference[1])
		}
	}
}

func dispatcherCommands(t *testing.T) []string {
	t.Helper()
	source, err := parser.ParseFile(token.NewFileSet(), "command_dispatch.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range source.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "dispatchCommand" {
			continue
		}
		for _, statement := range function.Body.List {
			dispatcher, ok := statement.(*ast.SwitchStmt)
			if !ok {
				continue
			}
			families := make([]string, 0, len(dispatcher.Body.List))
			for _, statement := range dispatcher.Body.List {
				for _, expression := range statement.(*ast.CaseClause).List {
					literal, ok := expression.(*ast.BasicLit)
					if !ok || literal.Kind != token.STRING {
						t.Fatal("expected a literal command in the public dispatcher")
					}
					name, err := strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatal(err)
					}
					families = append(families, name)
				}
			}
			return families
		}
	}
	t.Fatal("public command dispatcher switch is missing")
	return nil
}
