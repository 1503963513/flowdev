package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientReleaseConfigurationAndHTTP(t *testing.T) {
	env := map[string]string{"RELEASE_WINDOWS_VERSION": "1.2.3", "RELEASE_WINDOWS_URL": "https://downloads.example.com/flowdev.exe", "RELEASE_WINDOWS_NOTES": "更新"}
	load := func() (ClientReleases, error) { return LoadClientReleases(func(k string) string { return env[k] }) }
	releases, err := load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query  string
		status int
		body   string
	}{
		{"windows", http.StatusOK, `"version":"1.2.3"`}, {"macos", http.StatusNoContent, ""}, {"linux", http.StatusBadRequest, "invalid platform"},
	} {
		rec := httptest.NewRecorder()
		clientReleaseHandler(releases)(rec, httptest.NewRequest("GET", "/?platform="+tc.query, nil))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.body) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status=%d body=%s", tc.query, rec.Code, rec.Body.String())
		}
	}
	for _, address := range []string{"http://example.com/a", "https://user:pass@example.com/a", "https:///a", "javascript:alert(1)"} {
		env["RELEASE_WINDOWS_URL"] = address
		if _, err := load(); err == nil {
			t.Fatalf("accepted %q", address)
		}
	}
	env["RELEASE_WINDOWS_URL"] = "https://example.com/a"
	for _, version := range []string{"1.2", "1.2.3-beta", "01.2.3", "1000000000.0.0", ""} {
		env["RELEASE_WINDOWS_VERSION"] = version
		if _, err := load(); err == nil {
			t.Fatalf("accepted %q", version)
		}
	}
}
