package updater

import "testing"

func TestInstallerComesFromLatestRelease(t *testing.T) {
	if InstallerURL != "https://github.com/the-dreaming/eve/releases/latest/download/install.sh" {
		t.Fatalf("InstallerURL = %q", InstallerURL)
	}
}

func TestInstallationPrefixSupportsDirectInstalls(t *testing.T) {
	prefix, err := installationPrefix("/usr/local/bin/eve")
	if err != nil || prefix != "/usr/local" {
		t.Fatalf("installationPrefix = %q, %v", prefix, err)
	}
	if _, err := installationPrefix("/tmp/eve"); err == nil {
		t.Fatal("development executable was accepted for self-update")
	}
}
