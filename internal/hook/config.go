package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"eve/internal/agent"
)

func (adapter *Adapter) Install(home, executable string) (string, error) {
	path := filepath.Join(home, adapter.configPath)
	if err := validateExecutable(executable); err != nil {
		return path, err
	}
	return path, adapter.mergeConfig(path, executable)
}

func (adapter *Adapter) Remove(home, executable string) (string, error) {
	path := filepath.Join(home, adapter.configPath)
	return path, adapter.removeConfig(path, executable)
}

func (adapter *Adapter) Inspect(home string) (agent.Installation, error) {
	path := filepath.Join(home, adapter.configPath)
	state := agent.Installation{Path: path, Operations: make(map[agent.Operation]bool)}
	contents, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		state.Problem = "Eve hooks are missing; run `eve setup`"
		return state, nil
	}
	if err != nil {
		return state, err
	}
	var root map[string]any
	if err := json.Unmarshal(contents, &root); err != nil {
		return state, fmt.Errorf("invalid hook config: %s", path)
	}
	hooks, _ := root["hooks"].(map[string]any)
	adapter.inspectBindings(hooks, &state)
	return state, nil
}

func (adapter *Adapter) inspectBindings(hooks map[string]any, state *agent.Installation) {
	var executable string
	allInstalled, sameExecutable := true, true
	for _, binding := range adapter.bindings {
		path, found := adapter.findCommand(hooks, binding)
		state.Operations[binding.Operation] = state.Operations[binding.Operation] || found
		allInstalled = allInstalled && found
		if !found {
			continue
		}
		if executable == "" {
			executable = path
		}
		sameExecutable = sameExecutable && path == executable
	}
	if !allInstalled {
		state.Problem = "Eve hooks are missing; run `eve setup`"
		return
	}
	if sameExecutable {
		state.BridgeExecutable = executable
		state.BridgeExecutableOK = validateExecutable(executable) == nil
	}
	state.Ready = state.BridgeExecutableOK
	if !state.Ready {
		state.Problem = "The hook executable is unavailable; run `eve setup` and restart active client sessions"
	}
}

func (adapter *Adapter) findCommand(hooks map[string]any, binding Binding) (string, bool) {
	entries, _ := hooks[binding.Event].([]any)
	for _, rawEntry := range entries {
		entry, _ := rawEntry.(map[string]any)
		children, _ := entry["hooks"].([]any)
		for _, rawChild := range children {
			child, _ := rawChild.(map[string]any)
			command, _ := child["command"].(string)
			suffix := binding.commandSuffix(adapter.source)
			if strings.HasSuffix(command, suffix) && adapter.isEveHookCommand(command) {
				executable := strings.TrimSpace(strings.TrimSuffix(command, suffix))
				return strings.Trim(executable, `"`), true
			}
		}
	}
	return "", false
}

func validateExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("hook executable %q is unavailable: %w", path, err)
	}
	if info.IsDir() || runtime.GOOS != "windows" && info.Mode()&0111 == 0 {
		return fmt.Errorf("hook executable %q is not executable", path)
	}
	return nil
}

func (adapter *Adapter) removeConfig(path, executable string) error {
	contents, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	backupPath := path + ".eve.bak"
	if _, err := os.Stat(backupPath); os.IsNotExist(err) {
		_ = os.WriteFile(backupPath, contents, 0600)
	}
	var root map[string]any
	if err := json.Unmarshal(contents, &root); err != nil {
		return fmt.Errorf("invalid hook config: %s", path)
	}
	hooks, _ := root["hooks"].(map[string]any)
	if hooks == nil {
		return nil
	}
	if executable != "" {
		adapter.removeExecutableHooks(hooks, executable)
	}
	adapter.removeEveHooks(hooks)
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0600)
}

func (adapter *Adapter) mergeConfig(path, executable string) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	hooks, _ := root["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
		root["hooks"] = hooks
	}
	adapter.removeEveHooks(hooks)
	adapter.removeExecutableHooks(hooks, executable)
	for _, binding := range adapter.bindings {
		if binding.Operation == agent.Recall {
			removeLegacyPythonRecallHooks(hooks, binding.Event)
		}
		command := strconv.Quote(executable) + binding.commandSuffix(adapter.source)
		entries, _ := hooks[binding.Event].([]any)
		hooks[binding.Event] = append(entries, map[string]any{"hooks": []any{
			map[string]any{"type": "command", "command": command, "timeout": binding.HostTimeoutSeconds},
		}})
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0600)
}

func readConfig(path string) (map[string]any, error) {
	var root map[string]any
	contents, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(contents, &root) != nil {
			return nil, fmt.Errorf("invalid hook config: %s", path)
		}
		backupPath := path + ".eve.bak"
		if _, err := os.Stat(backupPath); os.IsNotExist(err) {
			_ = os.WriteFile(backupPath, contents, 0600)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, nil
}

func removeLegacyPythonRecallHooks(hooks map[string]any, event string) {
	if _, exists := hooks[event].([]any); exists {
		removeMatchingHooks(hooks, event, func(command string) bool {
			return strings.Contains(command, "recall.py")
		})
	}
}

func (adapter *Adapter) removeExecutableHooks(hooks map[string]any, executable string) {
	prefix := strconv.Quote(executable) + " hook "
	for _, event := range adapter.bindings {
		removeMatchingHooks(hooks, event.Event, func(command string) bool {
			return strings.HasPrefix(command, prefix)
		})
	}
}

func (adapter *Adapter) removeEveHooks(hooks map[string]any) {
	for _, event := range adapter.bindings {
		removeMatchingHooks(hooks, event.Event, func(command string) bool {
			return adapter.isEveHookCommand(command)
		})
	}
}

func removeMatchingHooks(hooks map[string]any, event string, matches func(string) bool) {
	entries, _ := hooks[event].([]any)
	keptEntries := make([]any, 0, len(entries))
	for _, rawEntry := range entries {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			keptEntries = append(keptEntries, rawEntry)
			continue
		}
		children, _ := entry["hooks"].([]any)
		keptChildren := make([]any, 0, len(children))
		for _, rawChild := range children {
			child, _ := rawChild.(map[string]any)
			command, _ := child["command"].(string)
			if !matches(command) {
				keptChildren = append(keptChildren, rawChild)
			}
		}
		if len(keptChildren) > 0 {
			entry["hooks"] = keptChildren
			keptEntries = append(keptEntries, entry)
		}
	}
	hooks[event] = keptEntries
}

func (adapter *Adapter) isEveHookCommand(command string) bool {
	for _, event := range adapter.bindings {
		suffix := event.commandSuffix(adapter.source)
		if !strings.HasSuffix(command, suffix) {
			continue
		}
		executable := strings.TrimSpace(strings.TrimSuffix(command, suffix))
		executable = strings.Trim(executable, `"`)
		return strings.EqualFold(filepath.Base(executable), "eve")
	}
	return false
}
