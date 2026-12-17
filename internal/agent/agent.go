package agent

import (
	"slices"
)

type Definition struct {
	Name  string
	Label string
}

var definitions = []Definition{
	{Name: "codex", Label: "Codex"},
	{Name: "claude", Label: "Claude Code"},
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
