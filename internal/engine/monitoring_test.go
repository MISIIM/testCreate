package engine

import "testing"

func TestMonitoringDefaultsAndIP(t *testing.T) {
	for _, tc := range []struct {
		raw, mode string
		limit     int
	}{{`{}`, "count", 3}, {`{"monitor_mode":"off"}`, "off", 3}, {`{"monitor_mode":"terminate","monitor_limit":0}`, "terminate", 0}, {`{"monitor_mode":"terminate","monitor_limit":101}`, "terminate", 3}} {
		mode, limit := monitorSettings([]byte(tc.raw))
		if mode != tc.mode || limit != tc.limit {
			t.Errorf("%s = %s %d", tc.raw, mode, limit)
		}
	}
	if nullIP("unknown") != nil || nullIP("") != nil || nullIP("203.0.113.1") != "203.0.113.1" || nullIP("2001:db8::1") != "2001:db8::1" {
		t.Fatal("IP normalization")
	}
}
