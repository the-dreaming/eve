package hook

import (
	"strings"
	"time"

	"eve/internal/agent"
)

type Binding struct {
	Event              string
	Operation          agent.Operation
	HostTimeoutSeconds int
	RequestTimeout     time.Duration
}

type operationRoute struct {
	endpoint      string
	writesContext bool
}

var routes = map[agent.Operation]operationRoute{
	agent.Bootstrap: {endpoint: "/bootstrap", writesContext: true},
	agent.Recall:    {endpoint: "/recall", writesContext: true},
	agent.Reset:     {endpoint: "/context/reset"},
	agent.Digest:    {endpoint: "/digest"},
}

func (adapter *Adapter) selectBinding(action, event string) (Binding, bool) {
	for _, binding := range adapter.bindings {
		if string(binding.Operation) == action || strings.EqualFold(event, binding.Event) {
			return binding, true
		}
	}
	if action == "" && event == "" {
		for _, binding := range adapter.bindings {
			if binding.Operation == adapter.defaultOperation {
				return binding, true
			}
		}
	}
	return Binding{}, false
}

func (binding Binding) commandSuffix(source string) string {
	return " hook " + string(binding.Operation) + " " + source
}
