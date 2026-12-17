package memory

import (
	"path/filepath"
	"testing"
)

func TestResolveProject(t *testing.T) {
	directory := filepath.Join("workspace", "checkout")
	for _, test := range []struct {
		name, explicit, directory, want string
	}{
		{name: "explicit wins", explicit: "  chosen-project  ", directory: directory, want: "chosen-project"},
		{name: "directory fallback", directory: directory + string(filepath.Separator), want: "checkout"},
		{name: "blank explicit project", explicit: " \t ", directory: directory, want: "checkout"},
		{name: "no directory", want: "unknown"},
		{name: "blank directory", directory: " \t ", want: "unknown"},
		{name: "root directory", directory: string(filepath.Separator), want: "unknown"},
		{name: "current directory", directory: ".", want: "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ResolveProject(test.explicit, test.directory); got != test.want {
				t.Fatalf("resolved project = %q, want %q", got, test.want)
			}
		})
	}
}
