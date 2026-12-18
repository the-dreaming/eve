package pi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"eve/internal/agent"
)

//go:embed eve.js
var extension []byte

type Installer struct{}

var _ agent.Installer = Installer{}

func extensionPath(home string) (string, error) {
	directory := normalizeShellPath(os.Getenv("PI_CODING_AGENT_DIR"), runtime.GOOS)
	if directory == "" {
		directory = filepath.Join(home, ".pi", "agent")
	} else if directory == "~" || strings.HasPrefix(directory, "~/") || (os.PathSeparator == '\\' && strings.HasPrefix(directory, `~\`)) {
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("cannot expand PI_CODING_AGENT_DIR %q: home directory must be absolute", directory)
		}
		if directory == "~" {
			directory = home
		} else {
			directory = filepath.Join(home, directory[2:])
		}
	} else if strings.HasPrefix(directory, "file://") {
		var err error
		directory, err = fileURLPath(directory)
		if err != nil {
			return "", fmt.Errorf("invalid PI_CODING_AGENT_DIR: %w", err)
		}
	}
	return filepath.Join(directory, "extensions", "eve", "index.js"), nil
}

var windowsShellPath = regexp.MustCompile(`(?i)^/(?:mnt/|cygdrive/)?([a-z])(?:/(.*))?$`)

func normalizeShellPath(value, platform string) string {
	if platform != "windows" || strings.HasPrefix(value, "//") || strings.Contains(value, `\`) {
		return value
	}
	match := windowsShellPath.FindStringSubmatch(value)
	if match == nil {
		return value
	}
	return strings.ToUpper(match[1]) + `:\` + strings.ReplaceAll(match[2], "/", `\`)
}

func fileURLPath(value string) (string, error) {
	parts := strings.SplitN(value, "#", 2)
	query := strings.SplitN(parts[0], "?", 2)
	query[0] = strings.ReplaceAll(query[0], `\`, "/")
	parts[0] = strings.Join(query, "?")
	u, err := url.Parse(strings.Join(parts, "#"))
	if err != nil || u.User != nil || u.Port() != "" || !utf8.ValidString(u.Path) || strings.ContainsRune(u.Path, 0) {
		return "", fmt.Errorf("invalid file URL %q", value)
	}
	lower := strings.ToLower(u.EscapedPath())
	if strings.Contains(lower, "%2f") || (runtime.GOOS == "windows" && strings.Contains(lower, "%5c")) {
		return "", fmt.Errorf("file URL contains encoded separator")
	}
	if runtime.GOOS == "windows" {
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return filepath.FromSlash("//" + u.Host + u.Path), nil
		}
		if len(u.Path) < 3 || u.Path[0] != '/' || !((u.Path[1] >= 'a' && u.Path[1] <= 'z') || (u.Path[1] >= 'A' && u.Path[1] <= 'Z')) || u.Path[2] != ':' {
			return "", fmt.Errorf("file URL must contain an absolute drive path")
		}
		return filepath.FromSlash(u.Path[1:]), nil
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", fmt.Errorf("file URL host must be localhost or empty")
	}
	if u.Path == "" {
		return "/", nil
	}
	return u.Path, nil
}

func matches(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, int64(len(extension))+1))
	if err != nil {
		return false, err
	}
	return bytes.Equal(contents, extension), nil
}

func conflict(path string) error {
	return fmt.Errorf("Pi extension %s is not the bundled Eve extension; remove or resolve it manually", path)
}

func competingEntry(path string) (string, error) {
	dir := filepath.Dir(path)
	index := filepath.Join(dir, "index.ts")
	if _, err := os.Lstat(index); err == nil {
		return index, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	manifest := filepath.Join(dir, "package.json")
	info, err := os.Stat(manifest)
	if os.IsNotExist(err) {
		// A dangling manifest symlink can become active later.
		if _, linkErr := os.Lstat(manifest); linkErr == nil {
			return manifest, nil
		} else if !os.IsNotExist(linkErr) {
			return "", linkErr
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return manifest, nil
	}
	contents, err := os.ReadFile(manifest)
	if err != nil {
		return "", err
	}
	var pkg struct {
		Pi struct {
			Extensions []string `json:"extensions"`
		} `json:"pi"`
	}
	if json.Unmarshal(bytes.TrimPrefix(contents, []byte("\xef\xbb\xbf")), &pkg) == nil && len(pkg.Pi.Extensions) > 0 {
		return manifest, nil
	}
	return "", nil
}

func competingConflict(path string) error {
	return fmt.Errorf("Pi extension entrypoint %s conflicts with the bundled Eve extension; resolve it manually", path)
}

func (Installer) Install(home, _ string) (string, error) {
	path, err := extensionPath(home)
	if err != nil {
		return "", err
	}
	competing, err := competingEntry(path)
	if err != nil {
		return path, err
	}
	if competing != "" {
		return path, competingConflict(competing)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return path, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		equal, checkErr := matches(path)
		if checkErr != nil {
			return path, checkErr
		}
		if !equal {
			return path, conflict(path)
		}
		return path, nil
	}
	if err != nil {
		return path, err
	}
	_, writeErr := file.Write(extension)
	closeErr := file.Close()
	if writeErr != nil {
		return path, writeErr
	}
	return path, closeErr
}

func (Installer) Remove(home, _ string) (string, error) {
	path, err := extensionPath(home)
	if err != nil {
		return "", err
	}
	equal, err := matches(path)
	if os.IsNotExist(err) {
		return path, nil
	}
	if err != nil {
		return path, err
	}
	if !equal {
		return path, conflict(path)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return path, err
	}
	return path, nil
}

func (Installer) Inspect(home string) (agent.Installation, error) {
	path, err := extensionPath(home)
	if err != nil {
		return agent.Installation{}, err
	}
	state := agent.Installation{Path: path, Operations: make(map[agent.Operation]bool)}
	competing, err := competingEntry(path)
	if err != nil {
		return state, err
	}
	if competing != "" {
		state.Problem = competingConflict(competing).Error()
		return state, nil
	}
	equal, err := matches(path)
	if os.IsNotExist(err) {
		state.Problem = "Eve Pi extension is missing; run `eve setup`"
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if !equal {
		state.Problem = conflict(path).Error()
		return state, nil
	}
	state.Ready = true
	for _, operation := range []agent.Operation{agent.Bootstrap, agent.Recall, agent.Reset, agent.Digest} {
		state.Operations[operation] = true
	}
	return state, nil
}
