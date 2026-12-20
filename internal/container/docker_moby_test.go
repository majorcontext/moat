package container

import (
	"net/netip"
	"testing"

	"github.com/moby/moby/api/types/network"
)

func TestBuildPortBindings(t *testing.T) {
	exposed, bindings, err := buildPortBindings(map[int]string{3000: "127.0.0.1", 8080: ""})
	if err != nil {
		t.Fatalf("buildPortBindings: %v", err)
	}
	p3000 := network.MustParsePort("3000/tcp")
	p8080 := network.MustParsePort("8080/tcp")
	if _, ok := exposed[p3000]; !ok {
		t.Errorf("3000/tcp not exposed")
	}
	if _, ok := exposed[p8080]; !ok {
		t.Errorf("8080/tcp not exposed")
	}
	if got := bindings[p3000][0].HostIP; got != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("3000/tcp HostIP = %v, want 127.0.0.1", got)
	}
	if got := bindings[p8080][0].HostIP; got.IsValid() {
		t.Errorf("8080/tcp HostIP = %v, want unset", got)
	}
	if got := bindings[p3000][0].HostPort; got != "" {
		t.Errorf("HostPort = %q, want empty", got)
	}
}

func TestBuildPortBindingsEmpty(t *testing.T) {
	exposed, bindings, err := buildPortBindings(nil)
	if err != nil || exposed != nil || bindings != nil {
		t.Fatalf("buildPortBindings(nil) = %v, %v, %v; want nil, nil, nil", exposed, bindings, err)
	}
}

func TestBuildPortBindingsRejectsBadHostIP(t *testing.T) {
	if _, _, err := buildPortBindings(map[int]string{3000: "localhost"}); err == nil {
		t.Fatal("expected error for non-IP host bind address")
	}
}

func TestParseDNSServers(t *testing.T) {
	got, err := parseDNSServers([]string{"8.8.8.8", "2001:4860:4860::8888"})
	if err != nil {
		t.Fatalf("parseDNSServers: %v", err)
	}
	want := []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("2001:4860:4860::8888")}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("parseDNSServers = %v, want %v", got, want)
	}
}

func TestParseDNSServersRejectsHostname(t *testing.T) {
	if _, err := parseDNSServers([]string{"8.8.8.8", "dns.google"}); err == nil {
		t.Fatal("expected error for hostname DNS server")
	}
}
