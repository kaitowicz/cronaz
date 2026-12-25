//go:build !windows

package logo

import (
	"io"
	"os"
)

// Na pozostałych platformach ANSI działa bez dodatkowej konfiguracji.
func enableVirtualTerminal() error {
	return nil
}

func isTerminalOutput(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
