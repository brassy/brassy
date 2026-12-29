//go:build !darwin

package about

// Show does nothing: the panel is macOS only.
func Show(Info) {}
