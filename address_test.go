package jellyapi

import "testing"

func TestServerAddress(t *testing.T) {
	for in, want := range map[string]string{
		"http://jellyfin:8096/web/#/home":                          "http://jellyfin:8096",
		"https://home.example/jellyfin/web/index.html#!/home.html": "https://home.example/jellyfin",
		"http://jellyfin:8096/":                                    "http://jellyfin:8096/",
		"https://home.example/web":                                 "https://home.example/web",
		"http://jellyfin:8096/?x=1":                                "http://jellyfin:8096/?x=1",
		"not an address":                                           "not an address",
		"":                                                         "",
	} {
		if got := ServerAddress(in); got != want {
			t.Errorf("ServerAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
