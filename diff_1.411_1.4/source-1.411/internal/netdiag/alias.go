package netdiag

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sync"
)

// Aliaser produces stable, per-report random aliases for addresses so that
// relationships survive but the addresses themselves do not.
type Aliaser struct {
	salt  [16]byte
	mu    sync.Mutex
	names map[string]string
}

// NewAliaser creates an aliaser with a fresh random salt.
func NewAliaser() (*Aliaser, error) {
	a := &Aliaser{names: make(map[string]string)}
	if _, err := rand.Read(a.salt[:]); err != nil {
		return nil, err
	}
	return a, nil
}

// Alias returns a stable alias such as "peer-1A2B3C" for one address and usage
// kind. The same address and kind always produce the same alias within a report.
func (a *Aliaser) Alias(kind string, value string) string {
	key := kind + "|" + value
	a.mu.Lock()
	defer a.mu.Unlock()
	if name, ok := a.names[key]; ok {
		return name
	}
	mac := hmac.New(sha256.New, a.salt[:])
	_, _ = mac.Write([]byte(key))
	sum := mac.Sum(nil)
	name := fmt.Sprintf("%s-%s", kind, hex.EncodeToString(sum[:3]))
	a.names[key] = name
	return name
}

// cgnatPrefix is the shared address space reserved for carrier-grade NAT.
var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// AddrClass returns a Chinese class label for an IPv4 address. It never infers
// NAT type or port mapping from the address class.
func AddrClass(addr netip.Addr) string {
	if !addr.IsValid() {
		return "无地址"
	}
	addr = addr.Unmap()
	switch {
	case addr.IsUnspecified():
		return "未指定"
	case addr.IsLoopback():
		return "回环"
	case addr.IsLinkLocalUnicast():
		return "链路本地"
	case addr.IsMulticast():
		return "组播"
	case cgnatPrefix.Contains(addr):
		return "共享地址段（100.64/10）"
	case addr.IsPrivate():
		return "私有"
	default:
		return "公网"
	}
}

// Describe renders an address as a random alias plus its class. Remote and
// local uses of the same address receive different aliases.
func (a *Aliaser) Describe(addr netip.Addr, remote bool) string {
	if !addr.IsValid() {
		return "—（无地址）"
	}
	kind := "local"
	if remote {
		kind = "peer"
	}
	return fmt.Sprintf("%s（%s）", a.Alias(kind, addr.String()), AddrClass(addr))
}

// describeKnown renders a configured server address. Public IPv4 literals may
// be shown directly because they identify the server, not the player. Private,
// shared and loopback addresses stay aliased.
func describeKnown(a *Aliaser, addr netip.Addr) (string, string) {
	class := AddrClass(addr)
	if class == "公网" {
		return addr.String(), class
	}
	return a.Alias("peer", addr.String()), class
}
