package urlnorm

import "testing"

func TestCheckBaseURLHost(t *testing.T) {
	for _, bad := range []string{"https://", "https:///v1", "https://:8080/v1", "/", "//", "api.example.com/v1", "localhost:11434", "127.0.0.1:8080/v1", "http://[::1"} {
		if CheckBaseURLHost(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"", "   ", "http://localhost:11434/v1", "http://[::1]:1234/v1", "HTTPS://A.example/x?y#z", "unix:///run/api.sock", "//host/v1"} {
		if p := CheckBaseURLHost(ok); p != nil {
			t.Errorf("%q rejected: %v", ok, p.Message)
		}
	}
}
