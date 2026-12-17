package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"eve/internal/agent"
)

func Setup(executable string) error {
	definitions := agent.Definitions()
	enabled := make([]string, 0, len(definitions))
	for _, target := range definitions {
		enabled = append(enabled, target.Name)
	}
	return Configure(executable, enabled)
}

func Configure(executable string, enabled []string) error {
	if err := validateExecutable(executable); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, target := range agent.Definitions() {
		path := filepath.Join(home, target.HookConfigPath)
		selected := slices.Contains(enabled, target.Name)
		var configureErr error
		if selected {
			configureErr = MergeConfig(path, executable, target.Name)
		} else {
			configureErr = RemoveConfig(path, target.Name, executable)
		}
		if configureErr != nil {
			return configureErr
		}
		if selected {
			fmt.Println("Hooks updated:", path)
		} else {
			fmt.Println("Hooks removed:", path)
		}
	}
	return nil
}

func RemoveAll() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, target := range agent.Definitions() {
		path := filepath.Join(home, target.HookConfigPath)
		if err := RemoveConfig(path, target.Name); err != nil {
			return err
		}
	}
	return nil
}

type ConfigurationState struct {
	Path             string `json:"path"`
	SessionBootstrap bool   `json:"session_bootstrap"`
	ContextReset     bool   `json:"context_reset"`
	PromptRecall     bool   `json:"prompt_recall"`
	SessionDigest    bool   `json:"session_digest"`
	Executable       string `json:"executable,omitempty"`
	ExecutableOK     bool   `json:"executable_ok"`
}

func InspectConfiguration(source string) (ConfigurationState, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return ConfigurationState{}, err
	}
	definition, known := agent.Lookup(source)
	if !known {
		return ConfigurationState{}, fmt.Errorf("unknown hook source %q", source)
	}
	path := filepath.Join(home, definition.HookConfigPath)
	state := ConfigurationState{Path: path}
	contents, err := os.ReadFile(path)
	if os.IsNotExist(err) {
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
	state.inspectEvents(hooks, source)

	return state, nil
}

func (state *ConfigurationState) inspectEvents(hooks map[string]any, source string) {
	var executable string
	allEventsMatch := true
	for _, event := range events {
		path, found := eventEveExecutable(hooks, event, source)
		switch event {
		case sessionStart:
			state.SessionBootstrap = found
		case preCompact:
			state.ContextReset = found
		case promptSubmit:
			state.PromptRecall = found
		case sessionEnd:
			state.SessionDigest = found
		}
		if executable == "" {
			executable = path
		}
		allEventsMatch = allEventsMatch && found && path == executable
	}
	if allEventsMatch {
		state.Executable = executable
		state.ExecutableOK = validateExecutable(executable) == nil
	}
}

func eventEveExecutable(hooks map[string]any, event hookEvent, source string) (string, bool) {
	entries, _ := hooks[event.name].([]any)
	for _, rawEntry := range entries {
		entry, _ := rawEntry.(map[string]any)
		children, _ := entry["hooks"].([]any)
		for _, rawChild := range children {
			child, _ := rawChild.(map[string]any)
			command, _ := child["command"].(string)
			suffix := event.commandSuffix(source)
			if strings.HasSuffix(command, suffix) && isEveHookCommand(command, source) {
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

func RemoveConfig(path, source string, executables ...string) error {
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
	for _, executable := range executables {
		removeExecutableHooks(hooks, executable)
	}
	removeEveHooks(hooks, source)
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0600)
}

func MergeConfig(path, executable, source string) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	hooks, _ := root["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
		root["hooks"] = hooks
	}
	removeLegacyPythonRecallHooks(hooks)
	removeEveHooks(hooks, source)
	removeExecutableHooks(hooks, executable)
	for _, event := range events {
		command := strconv.Quote(executable) + event.commandSuffix(source)
		entries, _ := hooks[event.name].([]any)
		hooks[event.name] = append(entries, map[string]any{"hooks": []any{
			map[string]any{"type": "command", "command": command, "timeout": event.hostTimeoutSeconds},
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

func removeLegacyPythonRecallHooks(hooks map[string]any) {
	if _, exists := hooks[promptSubmit.name].([]any); exists {
		removeMatchingHooks(hooks, promptSubmit.name, func(command string) bool {
			return strings.Contains(command, "recall.py")
		})
	}
}

func removeExecutableHooks(hooks map[string]any, executable string) {
	prefix := strconv.Quote(executable) + " hook "
	for _, event := range events {
		removeMatchingHooks(hooks, event.name, func(command string) bool {
			return strings.HasPrefix(command, prefix)
		})
	}
}

func removeEveHooks(hooks map[string]any, source string) {
	for _, event := range events {
		removeMatchingHooks(hooks, event.name, func(command string) bool {
			return isEveHookCommand(command, source)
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

func isEveHookCommand(command, source string) bool {
	for _, event := range events {
		suffix := event.commandSuffix(source)
		if !strings.HasSuffix(command, suffix) {
			continue
		}
		executable := strings.TrimSpace(strings.TrimSuffix(command, suffix))
		executable = strings.Trim(executable, `"`)
		return strings.EqualFold(filepath.Base(executable), "eve")
	}
	return false
}
