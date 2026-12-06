package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUninstallLaunchAgent(t *testing.T) {
	failure := errors.New("exit status 5")
	type reply struct {
		command string
		output  string
		err     error
	}
	for _, tc := range []struct {
		name    string
		replies []reply
		wantErr bool
	}{
		{"stops registered service", []reply{
			{"print", "running", nil},
			{"bootout", "", nil},
			{"print", "Could not find service com.eve.service", failure},
		}, false},
		{"delayed removal", []reply{
			{"print", "running", nil}, {"bootout", "", nil},
			{"print", "running", nil}, {"print", "Could not find service com.eve.service", failure},
		}, false},
		{"already stopped", []reply{{"print", "Could not find service com.eve.service", failure}}, false},
		{"inspection failure", []reply{{"print", "Operation not permitted", failure}}, true},
		{"stop failure", []reply{{"print", "running", nil}, {"bootout", "Operation not permitted", failure}}, true},
		{"still registered", []reply{{"print", "running", nil}, {"bootout", "", nil}, {"print", "running", nil}, {"print", "running", nil}}, true},
		{"verification failure", []reply{{"print", "running", nil}, {"bootout", "", nil}, {"print", "Operation not permitted", failure}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "com.eve.service.plist")
			if err := os.WriteFile(path, []byte("service definition"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			target := "gui/501/com.eve.service"
			err := uninstallLaunchAgentWithRetry(path, target, func(arguments ...string) ([]byte, error) {
				if calls >= len(tc.replies) {
					t.Fatalf("unexpected command: %v", arguments)
				}
				reply := tc.replies[calls]
				calls++
				if strings.Join(arguments, " ") != reply.command+" "+target {
					t.Fatalf("unexpected command: %v", arguments)
				}
				return []byte(reply.output), reply.err
			}, func(time.Duration) {}, 2)
			if (err != nil) != tc.wantErr {
				t.Fatalf("uninstall error = %v", err)
			}
			if calls != len(tc.replies) {
				t.Fatalf("got %d commands, want %d", calls, len(tc.replies))
			}
			_, statErr := os.Stat(path)
			if tc.wantErr && statErr != nil {
				t.Fatalf("service definition removed after failure: %v", statErr)
			}
			if !tc.wantErr && !os.IsNotExist(statErr) {
				t.Fatalf("service definition not removed: %v", statErr)
			}
		})
	}
}

func TestUninstallLaunchAgentWithoutPlist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.plist")
	err := uninstallLaunchAgent(path, "gui/501/com.eve.service", func(...string) ([]byte, error) {
		return []byte("Could not find service com.eve.service"), errors.New("exit status 113")
	})
	if err != nil {
		t.Fatal(err)
	}
}
