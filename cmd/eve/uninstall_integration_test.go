package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"eve/internal/integrations"
)

func TestUninstallIntegration(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("service manager fixture supports macOS and Linux")
	}
	for _, purge := range []bool{false, true} {
		name := "preserve"
		if purge {
			name = "purge"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, "bin")
			if err := os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			executable := filepath.Join(bin, "eve")
			build := exec.Command("go", "build", "-o", executable, ".")
			if output, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v: %s", err, output)
			}
			manager, script := "systemctl", "#!/bin/sh\nexit 0\n"
			service := filepath.Join(home, ".config", "systemd", "user", "eve.service")
			if runtime.GOOS == "darwin" {
				manager = "launchctl"
				service = filepath.Join(home, "Library", "LaunchAgents", "com.eve.service.plist")
				script = "#!/bin/sh\nif [ \"$1\" = bootout ]; then touch \"$HOME/stopping\"; exit 0; fi\nif [ -f \"$HOME/stopping\" ]; then if [ -f \"$HOME/checked\" ]; then echo 'Could not find service'; exit 113; fi; touch \"$HOME/checked\"; fi\necho running\n"
			}
			if err := os.WriteFile(filepath.Join(bin, manager), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(service), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(service, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			data := filepath.Join(home, "data")
			if err := os.MkdirAll(data, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(data, "marker"), []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(home, ".claude", "settings.json")
			claude, _ := integrations.Lookup("claude")
			if _, err := claude.Installer.Install(home, executable); err != nil {
				t.Fatal(err)
			}
			args := []string{"uninstall"}
			if purge {
				args = append(args, "--purge")
			}
			command := exec.Command(executable, args...)
			command.Env = append(os.Environ(), "HOME="+home, "EVE_HOME="+data, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("uninstall: %v: %s", err, output)
			}
			for _, path := range []string{executable, service} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("%s still exists: %v", path, err)
				}
			}
			_, err := os.Stat(filepath.Join(data, "marker"))
			if purge && !os.IsNotExist(err) || !purge && err != nil {
				t.Errorf("data state: %v", err)
			}
			contents, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(contents), executable) {
				t.Errorf("Eve hooks remain: %s", contents)
			}
		})
	}
}
