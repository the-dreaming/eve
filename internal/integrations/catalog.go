package integrations

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"eve/internal/agent"
	"eve/internal/conversation"
	"eve/internal/hook"
	"eve/internal/integrations/pi"
	"eve/internal/transcript"
)

type commandHook interface {
	Run(action, dataDirectory, listenAddress string, input io.Reader, output io.Writer)
}

type entry struct {
	agent.Definition
	commandHook    commandHook
	readTranscript transcript.Reader
}

var commandBindings = []hook.Binding{
	{Event: "PreCompact", Operation: agent.Reset, HostTimeoutSeconds: 2, RequestTimeout: 1500 * time.Millisecond},
	{Event: "SessionStart", Operation: agent.Bootstrap, HostTimeoutSeconds: 4, RequestTimeout: 3 * time.Second},
	{Event: "SessionEnd", Operation: agent.Digest, HostTimeoutSeconds: 12, RequestTimeout: 10 * time.Second},
	{Event: "UserPromptSubmit", Operation: agent.Recall, HostTimeoutSeconds: 4, RequestTimeout: 3 * time.Second},
}

var catalog = []entry{
	jsonHookClient("codex", "Codex", ".codex/hooks.json", "event", transcript.DecodeCodex, commandBindings),
	jsonHookClient("claude", "Claude Code", ".claude/settings.json", "hook_event_name", transcript.DecodeClaude, commandBindings),
	{Definition: agent.Definition{Name: "pi", Label: "Pi", Executable: "pi", Installer: pi.Installer{}}},
}

func jsonHookClient(name, label, configPath, eventField string, decoder transcript.LineDecoder, bindings []hook.Binding) entry {
	adapter := hook.NewAdapter(hook.Profile{
		Source: name, ConfigPath: configPath, EventField: eventField, DefaultOperation: agent.Recall, Bindings: bindings,
	})
	return entry{
		Definition:  agent.Definition{Name: name, Label: label, Executable: name, Installer: adapter},
		commandHook: adapter,
		readTranscript: func(ctx context.Context, request transcript.CaptureRequest) (conversation.Conversation, error) {
			return transcript.ReadJSONLines(ctx, request, decoder)
		},
	}
}

func Definitions() []agent.Definition {
	definitions := make([]agent.Definition, 0, len(catalog))
	for _, integration := range catalog {
		definitions = append(definitions, integration.Definition)
	}
	return definitions
}

func Lookup(name string) (agent.Definition, bool) {
	integration, found := find(name)
	return integration.Definition, found
}

func find(name string) (entry, bool) {
	for _, integration := range catalog {
		if integration.Name == name {
			return integration, true
		}
	}
	return entry{}, false
}

func RunHook(action, source, dataDirectory, listenAddress string, input io.Reader, output io.Writer) error {
	integration, found := find(source)
	if !found || integration.commandHook == nil {
		return fmt.Errorf("integration %q does not support command hooks", source)
	}
	integration.commandHook.Run(action, dataDirectory, listenAddress, input, output)
	return nil
}

func ReadTranscript(ctx context.Context, request transcript.CaptureRequest) (conversation.Conversation, error) {
	integration, found := find(request.Origin)
	if !found || integration.readTranscript == nil {
		return conversation.Conversation{}, fmt.Errorf("unsupported transcript origin %q", request.Origin)
	}
	return integration.readTranscript(ctx, request)
}

func Configure(executable string, enabled []string, output io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, integration := range catalog {
		path, err := configureInstallation(home, executable, integration, slices.Contains(enabled, integration.Name), output)
		if err != nil {
			return fmt.Errorf("%s integration (%s): %w", integration.Label, path, err)
		}
	}
	return nil
}

func configureInstallation(home, executable string, integration entry, enabled bool, output io.Writer) (string, error) {
	if enabled {
		path, err := integration.Installer.Install(home, executable)
		if err == nil {
			fmt.Fprintf(output, "%s integration configured at %s\n", integration.Label, path)
		}
		return path, err
	}
	path, err := integration.Installer.Remove(home, executable)
	if err == nil {
		fmt.Fprintf(output, "%s integration removed from %s\n", integration.Label, path)
	}
	return path, err
}

func RemoveAll() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, integration := range catalog {
		if _, err := integration.Installer.Remove(home, ""); err != nil {
			return err
		}
	}
	return nil
}
