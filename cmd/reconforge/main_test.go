package main

import "testing"

func TestDashboardListenAddressMustBeLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if _, err := normalizeLoopbackAddr(addr); err != nil {
			t.Errorf("expected %s to be accepted: %v", addr, err)
		}
	}
	for _, addr := range []string{":8080", "0.0.0.0:8080", "192.0.2.10:8080", "localhost:99999"} {
		if _, err := normalizeLoopbackAddr(addr); err == nil {
			t.Errorf("expected %s to be rejected", addr)
		}
	}
}
