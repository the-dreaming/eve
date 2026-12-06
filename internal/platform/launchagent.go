package platform

import (
	"fmt"
	"os"
	"strings"
)

func uninstallLaunchAgent(path, target string, launchctl func(...string) ([]byte, error)) error {
	loaded, err := launchAgentLoaded(target, launchctl)
	if err != nil {
		return err
	}
	if loaded {
		if output, err := launchctl("bootout", target); err != nil {
			return fmt.Errorf("stop %s: %w: %s", target, err, strings.TrimSpace(string(output)))
		}
		loaded, err = launchAgentLoaded(target, launchctl)
		if err != nil {
			return err
		}
		if loaded {
			return fmt.Errorf("service %s is still registered after bootout", target)
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func launchAgentLoaded(target string, launchctl func(...string) ([]byte, error)) (bool, error) {
	output, err := launchctl("print", target)
	if err == nil {
		return true, nil
	}
	message := strings.TrimSpace(string(output))
	if strings.Contains(message, "Could not find service") {
		return false, nil
	}
	return false, fmt.Errorf("inspect %s: %w: %s", target, err, message)
}
