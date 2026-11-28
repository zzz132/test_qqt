package netdiag

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestClassifyDialError(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	cases := []struct {
		name string
		err  error
		ctx  context.Context
		want string
	}{
		{"success", nil, context.Background(), ProbeOK},
		{"deadline", context.DeadlineExceeded, expired, ProbeTimeout},
		{"refused", syscall.Errno(10061), context.Background(), ProbeRefused},
		{"timeout", syscall.Errno(10060), context.Background(), ProbeTimeout},
		{"unreachable", syscall.Errno(10051), context.Background(), ProbeUnreachable},
		{"reset", syscall.Errno(10054), context.Background(), ProbeReset},
		{"other", errors.New("boom"), context.Background(), ProbeOther},
	}
	for _, test := range cases {
		if got := classifyDialError(test.err, test.ctx); got != test.want {
			t.Errorf("%s: classify = %s, want %s", test.name, got, test.want)
		}
	}
}

func TestTCPProbeSuccessAndRefused(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	plan := []ProbePlan{{
		Spec:      EndpointSpec{Label: "本地测试", Port: port},
		Addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}}
	observations := RunProbeRound(context.Background(), plan, 0, 1, 0)
	if len(observations) != 1 || len(observations[0].Attempts) != 1 {
		t.Fatalf("observations = %+v", observations)
	}
	if observations[0].Attempts[0].Category != ProbeOK {
		t.Fatalf("listening port category = %s, want ok", observations[0].Attempts[0].Category)
	}
	_ = listener.Close()
	observations = RunProbeRound(context.Background(), plan, 1, 2, time.Second)
	if len(observations) != 1 || observations[0].Attempts[0].Category != ProbeRefused {
		t.Fatalf("closed port observations = %+v, want refused", observations)
	}
}

func TestProbeRoundsRespectThreeAttemptLimit(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	plan := []ProbePlan{{
		Spec:      EndpointSpec{Label: "限额", Port: port},
		Addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	}}
	var total int
	for round := 0; round < MaxProbeAttempts; round++ {
		observations := RunProbeRound(context.Background(), plan, round, round+1, time.Duration(round)*time.Second)
		for _, observation := range observations {
			total += len(observation.Attempts)
			if observation.Attempts[0].Number != round+1 {
				t.Fatalf("attempt number = %d, want %d", observation.Attempts[0].Number, round+1)
			}
		}
	}
	if total != MaxProbeAttempts {
		t.Fatalf("total attempts = %d, want %d", total, MaxProbeAttempts)
	}
}

func TestUDPRemoteStateStaysUnknown(t *testing.T) {
	udp := CheckLocalUDP()
	if udp.RemoteStatus != "unknown" {
		t.Fatalf("remote UDP status = %s, want unknown", udp.RemoteStatus)
	}
	if udp.LoopbackStatus != "ok" {
		t.Fatalf("loopback status = %s, want ok", udp.LoopbackStatus)
	}
	report := sampleReport()
	report.UDP = udp
	report.Unverified = BuildUnverified(report)
	joined := strings.Join(report.Unverified, "\n")
	if !strings.Contains(joined, "远程 UDP") || strings.Contains(joined, "UDP 正常") {
		t.Fatalf("unverified UDP statement wrong: %s", joined)
	}
}

func TestDNSReportUsesAliasForPrivateAddress(t *testing.T) {
	aliaser, err := NewAliaser()
	if err != nil {
		t.Fatal(err)
	}
	private := netip.MustParseAddr("192.168.77.88")
	display := aliaser.Alias("peer", private.String()) + "（私有）"
	resolution := EndpointResolution{
		Key:         "tcp|192.168.77.88|18000",
		Spec:        EndpointSpec{Host: private.String(), IP: private},
		HostDisplay: display,
		HostType:    "私有",
		Addresses:   []netip.Addr{private},
		DNSStatus:   DNSLiteral,
	}
	reports := DNSReports(aliaser, []EndpointResolution{resolution})
	if len(reports) != 1 || reports[0].Host != display {
		t.Fatalf("DNS host = %+v, want alias %q", reports, display)
	}
	encoded, err := json.Marshal(reports)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), private.String()) {
		t.Fatalf("private address leaked in DNS report: %s", encoded)
	}
}
