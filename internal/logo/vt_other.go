//go:build !windows

package logo

// Na pozostałych platformach ANSI działa bez dodatkowej konfiguracji.
func enableVirtualTerminal() error {
	return nil
}
