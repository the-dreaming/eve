package agent

import "slices"

type Definition struct {
	Name           string
	Label          string
	HookConfigPath string
}

var definitions = []Definition{
	{Name: "codex", Label: "Codex", HookConfigPath: ".codex/hooks.json"},
	{Name: "claude", Label: "Claude Code", HookConfigPath: ".claude/settings.json"},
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
