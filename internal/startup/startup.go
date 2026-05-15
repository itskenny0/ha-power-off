// Package startup toggles the user-scoped Run registry key that makes
// Windows launch the (installed) tray binary on sign-in. Only meaningful
// in tray mode — service mode owns its own autostart via SCM.
package startup

const appName = "HAPower"
