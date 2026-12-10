package main

import "testing"

func TestInterfaceScore(t *testing.T) {
	tests := map[string]int{
		"wlan0":           4,
		"wlp2s0":          4,
		"Wi-Fi":           4,
		"en0":             4,
		"en1":             2,
		"eth0":            2,
		"Ethernet":        2,
		"docker0":         0,
		"vEthernet (WSL)": 0,
	}
	for name, want := range tests {
		if got := interfaceScore(name); got != want {
			t.Errorf("interfaceScore(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestLanIPFromEnvironment(t *testing.T) {
	tests := []struct {
		value, want string
		ok          bool
	}{
		{"192.168.1.15", "192.168.1.15", true},
		{" 10.0.0.2 ", "10.0.0.2", true},
		{"laptop", "", false},
		{"0.0.0.0", "", false},
		{"224.0.0.1", "", false},
		{"255.255.255.255", "", false},
		{"::1", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("TOSS_IP", tc.value)
			got, err := lanIP()
			if (err == nil) != tc.ok || got != tc.want {
				t.Fatalf("lanIP() = %q, %v", got, err)
			}
		})
	}
}
