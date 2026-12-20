package chain

import "testing"

func TestIOTAServiceURLMustBeLoopbackOrPrivate(t *testing.T) {
	for _, test := range []struct {
		url string
		ok  bool
	}{
		{"http://127.0.0.1:8091", true},
		{"http://localhost:8091", true},
		{"http://[::1]:8091", true},
		{"http://10.0.0.5:8091", true},
		{"http://172.18.0.4:8091", true},
		{"http://192.168.1.20:8091", true},
		{"http://8.8.8.8:8091", false},
		{"https://127.0.0.1:8091", false},
		{"http://user:secret@127.0.0.1:8091", false},
		{"http://127.0.0.1:8091/path", false},
		{"http://127.0.0.1:8091?token=x", false},
		{"http://:8091", false},
		{"http://iota.invalid:8091", false},
	} {
		err := checkIOTAServiceURL(t.Context(), test.url)
		if (err == nil) != test.ok {
			t.Errorf("%s: accepted=%v, want %v (%v)", test.url, err == nil, test.ok, err)
		}
	}
}
