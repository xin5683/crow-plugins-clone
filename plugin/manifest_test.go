package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
	"go.yaml.in/yaml/v4"
)

// TestManifestMatchesFlags checks that plugin.yaml declares every flag that
// reads a PLUGIN_* variable, under the name of its first such variable and
// with the others as aliases, and declares nothing else.
func TestManifestMatchesFlags(t *testing.T) {
	data, err := os.ReadFile("../plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Settings map[string]struct {
			Type    any      `yaml:"type"`
			Aliases []string `yaml:"aliases"`
		} `yaml:"settings"`
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}

	fromFlags := map[string]bool{}
	for _, flag := range globalFlags {
		doc, ok := flag.(cli.DocGenerationFlag)
		if !ok {
			continue
		}
		var names []string
		for _, env := range doc.GetEnvVars() {
			if name, ok := strings.CutPrefix(env, "PLUGIN_"); ok {
				names = append(names, strings.ToLower(name))
			}
		}
		if len(names) == 0 {
			continue
		}
		fromFlags[names[0]] = true

		setting, ok := manifest.Settings[names[0]]
		if !ok {
			t.Errorf("plugin.yaml does not declare the setting %q of flag %q", names[0], flag.Names()[0])
			continue
		}
		if !slices.Equal(setting.Aliases, names[1:]) {
			t.Errorf("setting %q: aliases are %v in plugin.yaml but %v in the flags", names[0], setting.Aliases, names[1:])
		}
		if typer, ok := flag.(cli.SchemaTyper); ok {
			want := typer.SchemaType()
			if want == "duration" {
				want = "string"
			}
			if !typeIncludes(setting.Type, want) {
				t.Errorf("setting %q: type is %v in plugin.yaml but %q in the flags", names[0], setting.Type, want)
			}
		}
	}

	for name := range manifest.Settings {
		if !fromFlags[name] {
			t.Errorf("plugin.yaml declares %q, which no flag reads", name)
		}
	}
}

func typeIncludes(declared any, want string) bool {
	switch v := declared.(type) {
	case string:
		return v == want
	case []any:
		return slices.Contains(v, any(want))
	}
	return false
}
