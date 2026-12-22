package main

import "testing"

func TestSSHPort(t *testing.T) {
	for raw, want := range map[string]int{"": 2222, "off": 0, "22": 22, "65535": 65535, "0": -1, "65536": -1, "-1": -1, "no": -1, "2222 ": -1} {
		got, err := sshPort(raw)
		if err != nil {
			got = -1
		}
		if got != want {
			t.Errorf("SSH_GATEWAY_PORT=%q is port %d, %v; want %d", raw, got, err, want)
		}
	}
}
