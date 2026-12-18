package pi

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"eve/internal/agent"
)

func TestInstallInspectRemove(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home := t.TempDir()
	installer := Installer{}
	path := filepath.Join(home, ".pi", "agent", "extensions", "eve", "index.js")
	state, err := installer.Inspect(home)
	if err != nil || state.Ready || state.Problem == "" || state.Path != path {
		t.Fatalf("missing: %+v, %v", state, err)
	}
	for i := 0; i < 2; i++ {
		got, err := installer.Install(home, "")
		if err != nil || got != path {
			t.Fatalf("install: %q %v", got, err)
		}
	}
	state, err = installer.Inspect(home)
	if err != nil || !state.Ready {
		t.Fatalf("inspect: %+v %v", state, err)
	}
	for _, op := range []agent.Operation{agent.Bootstrap, agent.Recall, agent.Reset, agent.Digest} {
		if !state.Operations[op] {
			t.Errorf("missing %s", op)
		}
	}
	for i := 0; i < 2; i++ {
		got, err := installer.Remove(home, "")
		if err != nil || got != path {
			t.Fatalf("remove: %q %v", got, err)
		}
	}
}

func TestLegacyExtensionRemainsUntouched(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	legacy := filepath.Join(dir, "extensions", "eve.js")
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	installer := Installer{}
	state, err := installer.Inspect(dir)
	if err != nil || state.Ready {
		t.Fatalf("legacy must not count as installed: %+v %v", state, err)
	}
	if _, err := installer.Install(dir, ""); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(dir, "extensions", "eve", "other.js")
	if err := os.WriteFile(unrelated, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []func(string, string) (string, error){installer.Install, installer.Remove, installer.Remove} {
		contents, err := os.ReadFile(legacy)
		if err != nil || string(contents) != "legacy" {
			t.Fatalf("legacy changed: %q %v", contents, err)
		}
		if _, err := operation(dir, ""); err != nil {
			t.Fatal(err)
		}
	}
	contents, err := os.ReadFile(legacy)
	if err != nil || string(contents) != "legacy" {
		t.Fatalf("legacy changed: %q %v", contents, err)
	}
	contents, err = os.ReadFile(unrelated)
	if err != nil || string(contents) != "other" {
		t.Fatalf("unrelated file changed: %q %v", contents, err)
	}
}

func TestTildeDirectoryLifecycle(t *testing.T) {
	for _, tc := range []struct{ value, subdir string }{
		{"~", ""}, {"~/", ""}, {"~/custom/agent", "custom/agent"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("PI_CODING_AGENT_DIR", tc.value)
			resolvedHome, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(home, tc.subdir, "extensions", "eve", "index.js")
			installer := Installer{}
			state, err := installer.Inspect(resolvedHome)
			if err != nil || state.Ready || state.Path != want {
				t.Fatalf("missing: %+v %v", state, err)
			}
			path, err := installer.Install(resolvedHome, "")
			if err != nil || path != want {
				t.Fatalf("install: %q %v", path, err)
			}
			state, err = installer.Inspect(resolvedHome)
			if err != nil || !state.Ready || state.Path != want {
				t.Fatalf("inspect: %+v %v", state, err)
			}
			path, err = installer.Remove(resolvedHome, "")
			if err != nil || path != want {
				t.Fatalf("remove: %q %v", path, err)
			}
			if _, err := os.Lstat(want); !os.IsNotExist(err) {
				t.Fatalf("extension remains: %v", err)
			}
		})
	}
}

func TestShellPathNormalization(t *testing.T) {
	for _, tc := range []struct{ input, windows string }{
		{"/mnt/c/Users/Name", `C:\Users\Name`}, {"/C/foo", `C:\foo`},
		{"/cygdrive/d/a/b", `D:\a\b`}, {"/c", `C:\`}, {"/mnt/z/", `Z:\`},
		{"//server/share", "//server/share"}, {`/c/foo\bar`, `/c/foo\bar`},
		{"/mnt/cc/foo", "/mnt/cc/foo"}, {"/cygdrive/1/foo", "/cygdrive/1/foo"},
		{"file:///c:/foo", "file:///c:/foo"}, {"~/foo", "~/foo"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := normalizeShellPath(tc.input, "windows"); got != tc.windows {
				t.Errorf("windows: got %q want %q", got, tc.windows)
			}
			if got := normalizeShellPath(tc.input, "linux"); got != tc.input {
				t.Errorf("unix: got %q want %q", got, tc.input)
			}
			t.Setenv("PI_CODING_AGENT_DIR", tc.input)
			dir := tc.input
			if runtime.GOOS == "windows" {
				dir = tc.windows
			}
			if strings.HasPrefix(dir, "~") || strings.HasPrefix(dir, "file://") {
				return
			}
			got, err := extensionPath(t.TempDir())
			want := filepath.Join(dir, "extensions", "eve", "index.js")
			if err != nil || got != want {
				t.Errorf("extensionPath: got %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestInvalidDirectory(t *testing.T) {
	for _, value := range []string{"file://remote/path", "file:///tmp/%2f", "file:///tmp/%FF", "file:///tmp/%zz"} {
		t.Run(value, func(t *testing.T) {
			if runtime.GOOS == "windows" && value == "file://remote/path" {
				t.Skip("Windows accepts UNC file URLs")
			}
			t.Setenv("PI_CODING_AGENT_DIR", value)
			installer := Installer{}
			home := t.TempDir()
			_, installErr := installer.Install(home, "")
			_, removeErr := installer.Remove(home, "")
			_, inspectErr := installer.Inspect(home)
			for _, err := range []error{installErr, removeErr, inspectErr} {
				if err == nil || !strings.Contains(err.Error(), "PI_CODING_AGENT_DIR") {
					t.Fatalf("expected clear error, got %v", err)
				}
			}
		})
	}
	t.Setenv("PI_CODING_AGENT_DIR", "~/agent")
	if _, err := extensionPath(""); err == nil {
		t.Fatal("accepted empty home")
	}
}

func TestDirectoryFormsLifecycle(t *testing.T) {
	base := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, filepath.Join(base, "relative"))
	if err != nil {
		t.Fatal(err)
	}
	urlDir := filepath.Join(base, "space # percent%")
	urlPath := filepath.ToSlash(urlDir)
	if runtime.GOOS == "windows" {
		urlPath = "/" + urlPath
	}
	fileURL := (&url.URL{Scheme: "file", Path: urlPath}).String()
	for _, tc := range []struct{ name, value, dir string }{
		{"absolute", filepath.Join(base, "abs", "..", "abs"), filepath.Join(base, "abs")},
		{"relative", relative, relative},
		{"file URL", fileURL + "?ignored#ignored", urlDir},
		{"localhost URL", strings.Replace(fileURL, "file:///", "file://localhost/", 1), urlDir},
		{"literal tilde username", "~eve-test-literal/agent", "~eve-test-literal/agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Literal relative paths resolve against the process working directory, as in Pi.
			if tc.name == "literal tilde username" {
				temp := t.TempDir()
				old, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chdir(temp); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chdir(old) })
			}
			t.Setenv("PI_CODING_AGENT_DIR", tc.value)
			want := filepath.Join(tc.dir, "extensions", "eve", "index.js")
			installer := Installer{}
			state, err := installer.Inspect(base)
			if err != nil || state.Ready || state.Path != want {
				t.Fatalf("missing: %+v %v", state, err)
			}
			path, err := installer.Install(base, "")
			if err != nil || path != want {
				t.Fatalf("install: %q %v", path, err)
			}
			state, err = installer.Inspect(base)
			if err != nil || !state.Ready || state.Path != want {
				t.Fatalf("inspect: %+v %v", state, err)
			}
			path, err = installer.Remove(base, "")
			if err != nil || path != want {
				t.Fatalf("remove: %q %v", path, err)
			}
		})
	}
}

func TestConflictsAndSymlinks(t *testing.T) {
	for _, kind := range []string{"different", "symlink", "dangling", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PI_CODING_AGENT_DIR", dir)
			path := filepath.Join(dir, "extensions", "eve", "index.js")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "different":
				if err := os.WriteFile(path, []byte("custom"), 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			default:
				target := filepath.Join(dir, "target")
				if kind == "symlink" {
					if err := os.WriteFile(target, extension, 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink: %v", err)
				}
			}
			installer := Installer{}
			if _, err := installer.Install(t.TempDir(), ""); err == nil {
				t.Fatal("install accepted conflict")
			}
			state, err := installer.Inspect(t.TempDir())
			if err != nil || state.Ready || state.Problem == "" || state.Path != path {
				t.Fatalf("inspect: %+v %v", state, err)
			}
			if _, err := installer.Remove(t.TempDir(), ""); err == nil {
				t.Fatal("remove accepted conflict")
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("conflict removed: %v", err)
			}
			if kind == "different" {
				contents, _ := os.ReadFile(path)
				if string(contents) != "custom" {
					t.Fatal("clobbered")
				}
			}
		})
	}
}

func TestEnvironmentResolvedAtRuntime(t *testing.T) {
	installer := Installer{}
	for i := 0; i < 2; i++ {
		dir := t.TempDir()
		t.Setenv("PI_CODING_AGENT_DIR", dir)
		path, err := installer.Install(t.TempDir(), "")
		if err != nil || path != filepath.Join(dir, "extensions", "eve", "index.js") {
			t.Fatalf("install: %s %v", path, err)
		}
	}
}

func TestCompetingEntrypoints(t *testing.T) {
	for _, tc := range []struct{ name, filename, content, link string }{
		{"typescript", "index.ts", "custom", ""},
		{"typescript symlink", "index.ts", "", "target"},
		{"typescript dangling symlink", "index.ts", "", "missing"},
		{"manifest", "package.json", `{"pi":{"extensions":["other.js"]}}`, ""},
		{"manifest names own file", "package.json", `{"pi":{"extensions":["index.js"]}}`, ""},
		{"manifest symlink", "package.json", "", "target"},
		{"manifest dangling symlink", "package.json", "", "missing"},
	} {
		for _, installed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/installed=%t", tc.name, installed), func(t *testing.T) {
				dir := t.TempDir()
				t.Setenv("PI_CODING_AGENT_DIR", dir)
				installer := Installer{}
				path := filepath.Join(dir, "extensions", "eve", "index.js")
				if installed {
					if _, err := installer.Install(dir, ""); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				competing := filepath.Join(filepath.Dir(path), tc.filename)
				if tc.link != "" {
					target := filepath.Join(dir, tc.link)
					if tc.link == "target" {
						if err := os.WriteFile(target, []byte(`{"pi":{"extensions":["other.js"]}}`), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Symlink(target, competing); err != nil {
						t.Skipf("symlink: %v", err)
					}
				} else if err := os.WriteFile(competing, []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
				state, err := installer.Inspect(dir)
				if err != nil || state.Ready || !strings.Contains(state.Problem, competing) || len(state.Operations) != 0 {
					t.Fatalf("inspect: %+v %v", state, err)
				}
				if _, err := installer.Install(dir, ""); err == nil || !strings.Contains(err.Error(), competing) {
					t.Fatalf("install: %v", err)
				}
				if !installed {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("created index.js: %v", err)
					}
				}
				if _, err := installer.Remove(dir, ""); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("index.js remains: %v", err)
				}
				if _, err := os.Lstat(competing); err != nil {
					t.Fatalf("competing entry removed: %v", err)
				}
				state, err = installer.Inspect(dir)
				if err != nil || state.Ready {
					t.Fatalf("after remove: %+v %v", state, err)
				}
			})
		}
	}
}

func TestBenignManifest(t *testing.T) {
	for _, content := range []string{`{"name":"other"}`, `{"pi":{"extensions":[]}}`, `{"pi":{"skills":["skill"]}}`, `not json`} {
		t.Run(content, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PI_CODING_AGENT_DIR", dir)
			manifest := filepath.Join(dir, "extensions", "eve", "package.json")
			if err := os.MkdirAll(filepath.Dir(manifest), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(manifest, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			installer := Installer{}
			if _, err := installer.Install(dir, ""); err != nil {
				t.Fatal(err)
			}
			state, err := installer.Inspect(dir)
			if err != nil || !state.Ready {
				t.Fatalf("inspect: %+v %v", state, err)
			}
			if _, err := installer.Remove(dir, ""); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(manifest)
			if err != nil || string(got) != content {
				t.Fatalf("manifest changed: %q %v", got, err)
			}
		})
	}
}

func TestInstalledLayoutPiDiscovery(t *testing.T) {
	pi, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi not installed")
	}
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	t.Setenv("EVE_HOME", dir)
	t.Setenv("PI_OFFLINE", "1")
	path, err := (Installer{}).Install(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	run := func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, pi, "--no-session", "--mode", "rpc", "--agent-dir", dir)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader("{\"id\":\"smoke\",\"type\":\"get_state\"}\n")
		output, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		return string(output), err
	}
	output, err := run()
	if err != nil || strings.Contains(output, "Failed to load extension") || !strings.Contains(output, `"id":"smoke"`) {
		t.Fatalf("installed extension failed: %v\n%s", err, output)
	}
	// Verify the same auto-discovery path is actually examined by Pi.
	if err := os.WriteFile(path, []byte("this is invalid syntax !\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output, _ = run()
	if !strings.Contains(output, "Failed to load extension") || !strings.Contains(output, "index.js") {
		t.Fatalf("Pi did not discover installed path: %s", output)
	}
}
