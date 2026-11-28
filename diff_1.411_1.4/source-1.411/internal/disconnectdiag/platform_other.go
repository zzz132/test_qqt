//go:build !windows

package disconnectdiag

import (
	"errors"
	"os"
)

func platformReady() error { return errors.New("掉线诊断工具仅支持 Windows") }

func finalPathOfFile(*os.File) (string, bool) { return "", false }

func reparsePoint(string) (bool, error) { return false, nil }

// DefaultDeps is unavailable outside Windows.
func DefaultDeps(*Config) Deps { return Deps{} }
