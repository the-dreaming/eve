package agent

import (
	"fmt"
	"slices"

	lucienagent "github.com/the-dreaming/lucien/agent"
)

type Definition struct {
	Name     string
	Label    string
	HookPath string
}

var definitions = []Definition{
	{Name: "codex", Label: "Codex", HookPath: ".codex/hooks.json"},
	{Name: "claude", Label: "Claude Code", HookPath: ".claude/settings.json"},
}

func Definitions() []Definition { return slices.Clone(definitions) }

func Lookup(name string) (Definition, bool) {
	for _, definition := range definitions {
		if definition.Name == name {
			return definition, true
		}
	}
	return Definition{}, false
}

func Factory(name, directory string) (func(string, string) (*lucienagent.AgentGenerator, error), error) {
	if _, ok := Lookup(name); !ok {
		return nil, fmt.Errorf("unsupported generation agent %q", name)
	}
	return lucienagent.Factory(name, directory)
}
