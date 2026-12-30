package server

import (
	"os/exec"
)

// OpenSettingsWindow opens the built-in local settings panel as a compact popup window
// when a Chromium-based browser is installed, falling back to xdg-open.
func OpenSettingsWindow(url string) {
	chromiumBins := []string{
		"chromium",
		"google-chrome",
		"google-chrome-stable",
		"microsoft-edge",
		"microsoft-edge-stable",
		"brave",
		"vivaldi",
	}
	for _, bin := range chromiumBins {
		if path, err := exec.LookPath(bin); err == nil {
			cmd := exec.Command(path, "--app="+url, "--window-size=600,760")
			if err := cmd.Start(); err == nil {
				go func() { _ = cmd.Wait() }()
				return
			}
		}
	}
	cmd := exec.Command("xdg-open", url)
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}
