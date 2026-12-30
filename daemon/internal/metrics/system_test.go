package metrics

import "testing"

func TestParsePingMs(t *testing.T) {
	sample := "64 bytes from 223.5.5.5: icmp_seq=1 ttl=115 time=14.6 ms"
	ms := parsePingMs(sample)
	if ms == nil || *ms != 15 {
		t.Fatalf("expected 15ms, got %v", ms)
	}
	if parsePingMs("no match") != nil {
		t.Fatalf("expected nil for invalid line")
	}
}

func TestSystemCollectorSample(t *testing.T) {
	c := NewSystemCollector()
	snap := c.Sample("test-host", "")
	if snap.Host != "test-host" {
		t.Fatalf("unexpected host: %s", snap.Host)
	}
	if snap.RAMTotalGB <= 0 || snap.UptimeSec <= 0 {
		t.Fatalf("expected valid RAM and uptime: %+v", snap)
	}
}
