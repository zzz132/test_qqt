//go:build !windows || !amd64

package clientlongsession

import (
	"errors"
	"time"
)

type candidate struct{ PID, Threads uint32 }
type process struct{ id Identity }
type windowCounts struct{}

func platformReady() error                                            { return errors.New("client observer requires Windows x64") }
func discover() ([]candidate, error)                                  { return nil, platformReady() }
func openProcess(candidate, string) (*process, error)                 { return nil, platformReady() }
func windowSnapshot(map[uint32]bool) (map[uint32]windowCounts, error) { return nil, platformReady() }
func (p *process) Close()                                             {}
func (p *process) Alive() (bool, *uint32)                             { return false, nil }
func (p *process) Metrics(*uint32, map[uint32]windowCounts) Metrics   { return Metrics{} }
func (p *process) Native(time.Time, int) NativeSample {
	return NativeSample{Status: "unsupported_platform"}
}
