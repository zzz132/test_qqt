//go:build windows

package disconnectdiag

import "time"

// DefaultDeps wires the read-only Windows implementations. The native
// auxiliary observer is the default; an explicitly configured snapshot file
// replaces it with the optional file adapter.
func DefaultDeps(cfg *Config) Deps {
	aux := AuxSource(newNativeObserver(cfg))
	if cfg.AuxSnapshot != "" {
		if fileAux := cfg.AuxSource(); fileAux != nil {
			aux = fileAux
		}
	}
	return Deps{
		Now:        time.Now,
		Discover:   discoverClientProcesses,
		Attach:     func(c Candidate) (Target, error) { return attach(c, cfg.ClientPath) },
		ReadTCP:    readTargetTCP,
		ReadIfaces: readInterfaces,
		Aux:        aux,
	}
}
