package agent

type Operation string

const (
	Bootstrap Operation = "bootstrap"
	Recall    Operation = "recall"
	Reset     Operation = "reset"
	Digest    Operation = "digest"
)

type Definition struct {
	Name, Label string
	Executable  string
	Installer   Installer
}

type Installer interface {
	Install(home, eveExecutable string) (path string, err error)
	Remove(home, eveExecutable string) (path string, err error)
	Inspect(home string) (Installation, error)
}

type Installation struct {
	Ready              bool
	Problem            string
	Path               string
	BridgeExecutable   string
	BridgeExecutableOK bool
	Operations         map[Operation]bool
}
