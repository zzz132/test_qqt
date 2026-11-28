// Package registrationip classifies registration peers against an offline,
// attributed risk snapshot. A miss means unknown, never proof of a safe IP.
package registrationip

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const MaxSnapshotBytes = 8 << 20
const maxPrefixes = 200000

//go:embed default-rules.json
var defaultRules []byte

type Config struct {
	Disabled   bool     `json:"disabled,omitempty"`
	RulesPath  string   `json:"rules_path,omitempty"`
	AllowCIDRs []string `json:"allow_cidrs,omitempty"`
	DenyCIDRs  []string `json:"deny_cidrs,omitempty"`
}

// Source retains the upstream identity, content digest and collection time.
// ValidUntil expires mutable observations instead of treating an old IP owner
// as permanently guilty. An expired feed is reported as unknown.
type Source struct {
	Name        string    `json:"name"`
	Category    string    `json:"category"`
	URL         string    `json:"url"`
	SHA256      string    `json:"sha256"`
	FetchedAt   time.Time `json:"fetched_at"`
	ValidUntil  time.Time `json:"valid_until"`
	Attribution string    `json:"attribution"`
	CIDRs       []string  `json:"cidrs"`
}

type Document struct {
	Version     int       `json:"version"`
	GeneratedAt time.Time `json:"generated_at"`
	Sources     []Source  `json:"sources"`
}

type interval struct{ first, last netip.Addr }
type feed struct {
	name, category string
	expires        time.Time
	ranges         []interval
}
type snapshot struct {
	generated time.Time
	digest    [32]byte
	feeds     []feed
}

type Policy struct {
	disabled bool
	path     string
	allow    []interval
	deny     []interval
	current  atomic.Pointer[snapshot]
}

type Decision struct {
	IP      netip.Addr
	Blocked bool
	Reason  string
	Source  string
	Stale   bool
}

var builtin = sync.OnceValues(func() (*snapshot, error) { return parseSnapshot(defaultRules) })

func Validate(config Config) error {
	_, _, err := parseOverrides(config)
	return err
}

func New(config Config) (*Policy, error) {
	allow, deny, err := parseOverrides(config)
	if err != nil {
		return nil, err
	}
	p := &Policy{disabled: config.Disabled, path: config.RulesPath, allow: allow, deny: deny}
	if p.disabled {
		return p, nil
	}
	var initial *snapshot
	if p.path == "" {
		initial, err = builtin()
	} else {
		initial, err = readSnapshot(p.path)
	}
	if err != nil {
		return nil, fmt.Errorf("registration IP rules: %w", err)
	}
	p.current.Store(initial)
	return p, nil
}

// Reload is for the maintenance worker, never the registration/room hot path.
// Validation completes before publication; bad or partial updates keep the
// last good snapshot. Concurrent checks read one immutable snapshot.
func (p *Policy) Reload() (bool, error) {
	if p.disabled || p.path == "" {
		return false, nil
	}
	next, err := readSnapshot(p.path)
	if err != nil {
		return false, err
	}
	previous := p.current.Load()
	if previous != nil {
		if previous.digest == next.digest {
			return false, nil
		}
		if next.generated.Before(previous.generated) {
			return false, fmt.Errorf("registration IP snapshot would move backwards")
		}
	}
	p.current.Store(next)
	return true, nil
}

// RemoteIP accepts only a numeric peer address with a real port. IPv4-mapped
// IPv6 is normalized before both lookup and the existing per-IP account limit.
func RemoteIP(remote string) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(remote)
	if err != nil || peer.Port() == 0 || peer.Addr().Zone() != "" {
		return netip.Addr{}, fmt.Errorf("invalid registration peer")
	}
	ip := peer.Addr().Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() || ip == netip.MustParseAddr("255.255.255.255") {
		return netip.Addr{}, fmt.Errorf("invalid registration peer")
	}
	return ip, nil
}

func (p *Policy) Check(remote string, now time.Time) Decision {
	ip, err := RemoteIP(remote)
	if err != nil {
		return Decision{Blocked: true, Reason: "invalid_peer"}
	}
	d := Decision{IP: ip, Reason: "unknown"}
	if p.disabled {
		d.Reason = "disabled"
		return d
	}
	if contains(p.deny, ip) {
		d.Blocked, d.Reason = true, "operator_deny"
		return d
	}
	if contains(p.allow, ip) {
		d.Reason = "operator_allow"
		return d
	}
	current := p.current.Load()
	for _, source := range current.feeds {
		if !now.Before(source.expires) {
			d.Stale = true
			continue
		}
		if contains(source.ranges, ip) {
			d.Blocked, d.Reason, d.Source = true, source.category, source.name
			return d
		}
	}
	return d
}

func parseOverrides(config Config) ([]interval, []interval, error) {
	if len(config.AllowCIDRs)+len(config.DenyCIDRs) > 4096 {
		return nil, nil, fmt.Errorf("registration_ip permits at most 4096 operator ranges")
	}
	allow, err := parseRanges(config.AllowCIDRs)
	if err != nil {
		return nil, nil, fmt.Errorf("registration_ip.allow_cidrs: %w", err)
	}
	deny, err := parseRanges(config.DenyCIDRs)
	if err != nil {
		return nil, nil, fmt.Errorf("registration_ip.deny_cidrs: %w", err)
	}
	return allow, deny, nil
}

func readSnapshot(path string) (*snapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, MaxSnapshotBytes+1))
	if err != nil {
		return nil, err
	}
	return parseSnapshot(raw)
}

func parseSnapshot(raw []byte) (*snapshot, error) {
	if len(raw) > MaxSnapshotBytes {
		return nil, fmt.Errorf("IP snapshot exceeds %d bytes", MaxSnapshotBytes)
	}
	var document Document
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("trailing snapshot data")
	}
	if document.Version != 1 || document.GeneratedAt.IsZero() || len(document.Sources) == 0 || len(document.Sources) > 32 {
		return nil, fmt.Errorf("invalid IP snapshot header")
	}
	result := &snapshot{generated: document.GeneratedAt, digest: sha256.Sum256(raw)}
	seen := make(map[string]bool)
	total := 0
	for _, source := range document.Sources {
		if source.Name == "" || len(source.Name) > 80 || strings.ContainsAny(source.Name, "\r\n\t") || seen[source.Name] {
			return nil, fmt.Errorf("invalid/duplicate IP source name")
		}
		seen[source.Name] = true
		switch source.Category {
		case "datacenter", "vpn", "proxy", "tor", "high_risk":
		default:
			return nil, fmt.Errorf("invalid IP source category %q", source.Category)
		}
		digest, digestErr := hex.DecodeString(source.SHA256)
		if !strings.HasPrefix(source.URL, "https://") || digestErr != nil || len(digest) != sha256.Size || source.Attribution == "" || source.FetchedAt.IsZero() || !source.ValidUntil.After(source.FetchedAt) || source.ValidUntil.Sub(source.FetchedAt) > 31*24*time.Hour || source.FetchedAt.After(document.GeneratedAt) {
			return nil, fmt.Errorf("invalid metadata for IP source %q", source.Name)
		}
		total += len(source.CIDRs)
		if len(source.CIDRs) == 0 || total > maxPrefixes {
			return nil, fmt.Errorf("invalid IP source size")
		}
		ranges, err := parseRanges(source.CIDRs)
		if err != nil {
			return nil, fmt.Errorf("IP source %s: %w", source.Name, err)
		}
		result.feeds = append(result.feeds, feed{source.Name, source.Category, source.ValidUntil, ranges})
	}
	return result, nil
}

func parseRanges(cidrs []string) ([]interval, error) {
	ranges := make([]interval, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil || prefix.Bits() == 0 || prefix != prefix.Masked() || prefix.Addr().Is4In6() {
			return nil, fmt.Errorf("invalid canonical IPv4/IPv6 CIDR %q", cidr)
		}
		first := prefix.Addr()
		last := first.As16()
		bits := prefix.Bits()
		if first.Is4() {
			bits += 96
		}
		for bit := bits; bit < 128; bit++ {
			last[bit/8] |= 1 << (7 - bit%8)
		}
		end := netip.AddrFrom16(last)
		if first.Is4() {
			end = end.Unmap()
		}
		ranges = append(ranges, interval{first, end})
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].first.Less(ranges[j].first) })
	merged := ranges[:0]
	for _, candidate := range ranges {
		if len(merged) != 0 {
			last := &merged[len(merged)-1]
			if candidate.first.BitLen() == last.first.BitLen() && (candidate.first.Compare(last.last) <= 0 || candidate.first == last.last.Next()) {
				if candidate.last.Compare(last.last) > 0 {
					last.last = candidate.last
				}
				continue
			}
		}
		merged = append(merged, candidate)
	}
	return merged, nil
}

func contains(ranges []interval, ip netip.Addr) bool {
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i].first.Compare(ip) > 0 }) - 1
	return i >= 0 && ip.BitLen() == ranges[i].first.BitLen() && ip.Compare(ranges[i].last) <= 0
}
