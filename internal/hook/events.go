package hook

import (
	"strings"
	"time"
)

type hookEvent struct {
	name, action, endpoint string
	hostTimeoutSeconds     int
	requestTimeout         time.Duration
	writesContext          bool
}

var (
	preCompact = hookEvent{
		name: "PreCompact", action: "reset", endpoint: "/context/reset",
		hostTimeoutSeconds: 2, requestTimeout: 1500 * time.Millisecond, writesContext: false,
	}
	sessionStart = hookEvent{
		name: "SessionStart", action: "bootstrap", endpoint: "/bootstrap",
		hostTimeoutSeconds: 4, requestTimeout: 3 * time.Second, writesContext: true,
	}
	sessionEnd = hookEvent{
		name: "SessionEnd", action: "digest", endpoint: "/digest",
		hostTimeoutSeconds: 12, requestTimeout: 10 * time.Second, writesContext: false,
	}
	promptSubmit = hookEvent{
		name: "UserPromptSubmit", action: "recall", endpoint: "/recall",
		hostTimeoutSeconds: 4, requestTimeout: 3 * time.Second, writesContext: true,
	}

	events = [...]hookEvent{preCompact, sessionStart, sessionEnd, promptSubmit}
)

func selectEvent(action, claudeEvent, codexEvent string) hookEvent {
	for _, event := range events {
		if event.action == action || strings.EqualFold(claudeEvent, event.name) || strings.EqualFold(codexEvent, event.name) {
			return event
		}
	}
	return promptSubmit
}

func (event hookEvent) commandSuffix(source string) string {
	return " hook " + event.action + " " + source
}
