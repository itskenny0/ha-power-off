package haclient

import (
	"os/exec"
	"runtime"
)

// OpenBrowser launches url in the user's default browser. Exported so the
// rest of the app can reuse it for the "Open Home Assistant" / "Open
// Settings" actions.
func OpenBrowser(url string) error { return openBrowser(url) }

// openBrowser launches url in the user's default browser. We only ship to
// Windows but keep darwin/linux fallbacks for dev builds.
//
// Note: when called from a Windows service running as LocalSystem this opens
// the browser in session 0 — i.e. nowhere visible. Service-mode callers
// should use the OnAuthURL hook on AuthorizeOptions to push the URL to the
// user's existing settings tab instead.
func openBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		// rundll32 url.dll,FileProtocolHandler — handler invocation that
		// doesn't flash a console window.
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
