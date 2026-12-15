package config

import "testing"

func TestIPWhitelist(t *testing.T) {
	raw := "127.0.0.1, 192.168.1.32/27, 192.168.1.64/26, 192.168.1.128/25, 172.20.0.0/12"
	wl := ParseIPWhitelist(raw)

	cases := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:54321", true},
		{"::ffff:127.0.0.1", true},
		{"192.168.1.32", true},
		{"192.168.1.63", true},
		{"192.168.1.64", true},
		{"192.168.1.105:34533", true},
		{"[::ffff:192.168.1.200]:12345", true},
		{"172.20.1.5", true},
		{"172.16.0.1", true}, // 172.20.0.0/12 masked -> 172.16.0.0/12
		{"172.31.255.254", true},
		{"192.168.1.1", false}, // below .32
		{"192.168.1.31", false},
		{"172.32.0.1", false},
		{"10.0.0.1", false},
		{"8.8.8.8", false},
	}

	for _, tc := range cases {
		got := wl.ContainsIP(tc.ip)
		if got != tc.want {
			t.Errorf("ContainsIP(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}
