package netdiag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	probeDialTimeout = 3 * time.Second
	dnsTimeout       = 4 * time.Second
)

// EndpointResolution is the DNS result for one configured endpoint.
type EndpointResolution struct {
	Key         string
	Spec        EndpointSpec
	HostDisplay string
	HostType    string
	Addresses   []netip.Addr
	DNSStatus   string
}

// ProbePlan is one TCP endpoint selected for active checks.
type ProbePlan struct {
	Spec        EndpointSpec
	Addresses   []netip.Addr
	HostDisplay string
	HostType    string
	DNSStatus   string
}

type lookupIPv4Func func(ctx context.Context, host string) ([]netip.Addr, error)

func defaultLookupIPv4(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}

// ResolveEndpoints resolves every configured endpoint host once. UDP hosts are
// resolved for comparison only; they are never dialed.
func ResolveEndpoints(ctx context.Context, loaded *LoadedConfig, aliaser *Aliaser) []EndpointResolution {
	return resolveEndpointsWith(ctx, loaded, aliaser, defaultLookupIPv4)
}

func resolveEndpointsWith(ctx context.Context, loaded *LoadedConfig, aliaser *Aliaser, lookup lookupIPv4Func) []EndpointResolution {
	budgetCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type cachedResolution struct {
		addresses []netip.Addr
		status    string
	}
	cache := make(map[string]cachedResolution)
	resolutions := make([]EndpointResolution, 0, len(loaded.Endpoints))
	for _, spec := range loaded.Endpoints {
		resolution := EndpointResolution{
			Key:  spec.key(),
			Spec: spec,
		}
		resolution.HostDisplay, resolution.HostType = DescribeEndpoint(aliaser, spec)
		if spec.IP.IsValid() {
			resolution.Addresses = []netip.Addr{spec.IP}
			resolution.DNSStatus = DNSLiteral
		} else {
			key := strings.ToLower(spec.Host)
			cached, ok := cache[key]
			if !ok {
				cached.addresses, cached.status = resolveHostWith(budgetCtx, lookup, spec.Host)
				cache[key] = cached
			}
			resolution.Addresses = cached.addresses
			resolution.DNSStatus = cached.status
		}
		resolutions = append(resolutions, resolution)
	}
	return resolutions
}

func resolveHostWith(parent context.Context, lookup lookupIPv4Func, host string) ([]netip.Addr, string) {
	ctx, cancel := context.WithTimeout(parent, dnsTimeout)
	defer cancel()
	addrs, err := lookup(ctx, host)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, "timeout"
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return nil, "dns_error"
		}
		return nil, "error"
	}
	seen := make(map[netip.Addr]bool)
	var result []netip.Addr
	for _, addr := range addrs {
		addr = addr.Unmap()
		if !addr.Is4() || seen[addr] {
			continue
		}
		seen[addr] = true
		result = append(result, addr)
		if len(result) >= 8 {
			break
		}
	}
	if len(result) == 0 {
		return nil, "no_ipv4"
	}
	return result, DNSOK
}

// SelectProbePlans picks at most maxProbeEndpoints TCP endpoints in configured
// order. Each endpoint is dialed at most MaxProbeAttempts times in total.
func SelectProbePlans(loaded *LoadedConfig, resolutions []EndpointResolution) []ProbePlan {
	byKey := make(map[string]EndpointResolution, len(resolutions))
	for _, resolution := range resolutions {
		byKey[resolution.Key] = resolution
	}
	var plans []ProbePlan
	for _, spec := range loaded.Endpoints {
		if spec.Proto != "tcp" || len(plans) >= maxProbeEndpoints {
			continue
		}
		resolution, ok := byKey[spec.key()]
		if !ok {
			continue
		}
		plans = append(plans, ProbePlan{
			Spec:        spec,
			Addresses:   resolution.Addresses,
			HostDisplay: resolution.HostDisplay,
			HostType:    resolution.HostType,
			DNSStatus:   resolution.DNSStatus,
		})
	}
	return plans
}

// DNSReports builds the DNS section, showing raw addresses only for public
// IPv4 results. Private or shared results stay aliased.
func DNSReports(aliaser *Aliaser, resolutions []EndpointResolution) []DNSReport {
	seen := make(map[string]bool)
	var reports []DNSReport
	for _, resolution := range resolutions {
		host := resolution.HostDisplay
		key := strings.ToLower(resolution.Spec.Host)
		if seen[key] {
			continue
		}
		seen[key] = true
		report := DNSReport{Host: host, Status: resolution.DNSStatus, Category: resolution.DNSStatus}
		for _, addr := range resolution.Addresses {
			class := AddrClass(addr)
			if class == "公网" {
				report.Addresses = append(report.Addresses, addr.String())
			} else {
				report.Addresses = append(report.Addresses, aliaser.Alias("resolved", addr.String())+"（"+class+"）")
			}
		}
		reports = append(reports, report)
	}
	sort.SliceStable(reports, func(i, j int) bool { return reports[i].Host < reports[j].Host })
	return reports
}

// DescribeEndpoint renders a configured endpoint without exposing private or
// shared local addresses.
func DescribeEndpoint(aliaser *Aliaser, spec EndpointSpec) (string, string) {
	if spec.IP.IsValid() {
		return describeKnown(aliaser, spec.IP)
	}
	return spec.Host, "域名"
}

// BuildEndpointReports renders all configured endpoints plus probe state.
func BuildEndpointReports(loaded *LoadedConfig, plans []ProbePlan, aliaser *Aliaser) []EndpointReport {
	planByKey := make(map[string]ProbePlan, len(plans))
	for _, plan := range plans {
		planByKey[plan.Spec.key()] = plan
	}
	reports := make([]EndpointReport, 0, len(loaded.Endpoints))
	for _, spec := range loaded.Endpoints {
		target, class := DescribeEndpoint(aliaser, spec)
		report := EndpointReport{
			Label:       spec.Label,
			ConfigFile:  spec.ConfigFile,
			Proto:       spec.Proto,
			Tier:        spec.Tier,
			Target:      target,
			AddressType: class,
			Port:        spec.Port,
		}
		if plan, ok := planByKey[spec.key()]; ok {
			report.Probed = len(plan.Addresses) > 0
			if !report.Probed {
				report.ProbeNote = "域名解析失败，未发起连接"
			}
		} else if spec.Proto == "udp" {
			report.ProbeNote = "本版不主动探测远程 UDP"
		} else {
			report.ProbeNote = "端点数量超过上限，本版未测试"
		}
		reports = append(reports, report)
	}
	return reports
}

// KnownServerDisplays maps configured and resolved addresses to display text
// for passive connection rows. Only public addresses are shown directly.
func KnownServerDisplays(aliaser *Aliaser, loaded *LoadedConfig, resolutions []EndpointResolution) map[netip.Addr]string {
	known := make(map[netip.Addr]string)
	for _, spec := range loaded.Endpoints {
		if spec.IP.IsValid() {
			target, _ := describeKnown(aliaser, spec.IP)
			known[spec.IP] = target
		}
	}
	for _, resolution := range resolutions {
		for _, addr := range resolution.Addresses {
			target, _ := describeKnown(aliaser, addr)
			known[addr] = target
		}
	}
	return known
}

// CompareChannelAddresses compares the launcher target with P2P TCP, P2P UDP and
// STUN by resolved IPv4 overlap. Different host strings alone never prove a
// mismatch: a domain and the IPv4 written into the ini by the launcher are a
// normal combination.
func CompareChannelAddresses(loaded *LoadedConfig, resolutions []EndpointResolution) []ConfigNote {
	main, ok := firstResolution(resolutions, "启动器检查目标")
	if !ok {
		if len(resolutions) > 0 {
			return []ConfigNote{{Severity: SeverityInfo, Text: "未取得启动器检查目标，无法比较各通道是否指向同一服务器。"}}
		}
		return nil
	}
	mainAddresses := make(map[netip.Addr]bool)
	for _, addr := range main.Addresses {
		mainAddresses[addr] = true
	}
	var notes []ConfigNote
	for _, label := range []string{"P2P TCP", "P2P UDP", "STUN UDP"} {
		other, found := firstResolution(resolutions, label)
		if !found {
			continue
		}
		if strings.EqualFold(other.Spec.Host, main.Spec.Host) {
			continue
		}
		if len(main.Addresses) == 0 || len(other.Addresses) == 0 {
			notes = append(notes, ConfigNote{
				Severity: SeverityInfo,
				Text:     fmt.Sprintf("尚未比较：%s 与启动器目标没有同时取得 IPv4 解析结果，不能判断是否指向同一服务器。", label),
			})
			continue
		}
		overlap := false
		for _, addr := range other.Addresses {
			if mainAddresses[addr] {
				overlap = true
				break
			}
		}
		if !overlap {
			notes = append(notes, ConfigNote{
				Severity: SeverityNotice,
				Text:     fmt.Sprintf("可能错配：%s 解析到的 IPv4 地址与启动器目标没有重叠；多服务器或多线路部署也可能出现这种情况，不能单凭此项判定故障。", label),
			})
		}
	}
	return notes
}

func firstResolution(resolutions []EndpointResolution, labelPrefix string) (EndpointResolution, bool) {
	for _, resolution := range resolutions {
		for _, label := range strings.Split(resolution.Spec.Label, "、") {
			if strings.HasPrefix(label, labelPrefix) {
				return resolution, true
			}
		}
	}
	return EndpointResolution{}, false
}

// RunProbeRound performs one connection attempt per endpoint with bounded
// concurrency. Attempt numbers continue across rounds; the caller caps rounds
// at MaxProbeAttempts so no endpoint is dialed more than three times.
func RunProbeRound(parent context.Context, plans []ProbePlan, round, attemptNumber int, offset time.Duration) []ProbeObservation {
	type result struct {
		index   int
		attempt ProbeAttempt
	}
	results := make(chan result, len(plans))
	semaphore := make(chan struct{}, MaxProbeConcurrency)
	var wg sync.WaitGroup
	for index, plan := range plans {
		if len(plan.Addresses) == 0 {
			continue
		}
		index, plan := index, plan
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-parent.Done():
				return
			}
			if parent.Err() != nil {
				return
			}
			milliseconds, category := dialTCPOnce(parent, plan.Addresses[0], plan.Spec.Port)
			if parent.Err() != nil {
				return
			}
			results <- result{
				index: index,
				attempt: ProbeAttempt{
					Number:        attemptNumber,
					Milliseconds:  milliseconds,
					Category:      category,
					CategoryLabel: ProbeCategoryLabel(category),
				},
			}
		}()
	}
	wg.Wait()
	close(results)
	byIndex := make(map[int]ProbeAttempt)
	for item := range results {
		byIndex[item.index] = item.attempt
	}
	var observations []ProbeObservation
	for index, plan := range plans {
		attempt, ok := byIndex[index]
		if !ok {
			continue
		}
		observations = append(observations, ProbeObservation{
			Round:         round,
			OffsetSeconds: int(offset / time.Second),
			Endpoint:      plan.Spec.Label,
			Target:        plan.HostDisplay,
			Port:          plan.Spec.Port,
			Attempts:      []ProbeAttempt{attempt},
		})
	}
	return observations
}

func dialTCPOnce(ctx context.Context, addr netip.Addr, port int) (int64, string) {
	dialCtx, cancel := context.WithTimeout(ctx, probeDialTimeout)
	defer cancel()
	dialer := net.Dialer{}
	start := time.Now()
	conn, err := dialer.DialContext(dialCtx, "tcp4", net.JoinHostPort(addr.String(), strconv.Itoa(port)))
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return elapsed, classifyDialError(err, dialCtx)
	}
	_ = conn.Close()
	return elapsed, ProbeOK
}

func classifyDialError(err error, ctx context.Context) string {
	if err == nil {
		return ProbeOK
	}
	if ctx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
		return ProbeTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ProbeTimeout
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ProbeDNS
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch uintptr(errno) {
		case 10061, 10053:
			return ProbeRefused
		case 10060:
			return ProbeTimeout
		case 10051, 10050, 10065, 10064:
			return ProbeUnreachable
		case 10054:
			return ProbeReset
		}
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return ProbeRefused
	}
	return ProbeOther
}

// CheckLocalUDP performs a single loopback send/receive. It deliberately does
// not send any remote UDP packet because no account-free server response
// protocol is confirmed.
func CheckLocalUDP() UDPReport {
	report := UDPReport{
		RemoteStatus: "unknown",
		RemoteNote:   "本版没有已证实、无需账号的远程 UDP 响应协议，因此不发送探测包；远程 UDP 是否可用保持未知。发送成功或没有回应都不能用来判断 UDP 通或堵。",
		LoopbackNote: "仅在本机回环地址收发一次，只证明本机 UDP 协议栈可用，不代表游戏 UDP 通道、服务器或房主可达。",
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		report.LoopbackStatus = "unavailable"
		return report
	}
	defer conn.Close()
	payload := []byte{0x51, 0x51, 0x54, 0x31}
	start := time.Now()
	if _, err := conn.WriteToUDP(payload, conn.LocalAddr().(*net.UDPAddr)); err != nil {
		report.LoopbackStatus = "failed"
		return report
	}
	_ = conn.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	buffer := make([]byte, 32)
	n, _, err := conn.ReadFromUDP(buffer)
	elapsed := time.Since(start).Milliseconds()
	if err == nil && n == len(payload) && bytes.Equal(buffer[:n], payload) {
		report.LoopbackStatus = "ok"
		report.LoopbackMS = elapsed
		return report
	}
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			report.LoopbackStatus = "timeout"
			return report
		}
	}
	report.LoopbackStatus = "failed"
	return report
}
