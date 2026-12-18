package auth

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

type ClientRelease struct {
	Version     string `json:"version"`
	DownloadURL string `json:"download_url"`
	Notes       string `json:"notes"`
}

type ClientReleases map[string]ClientRelease

var clientVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// LoadClientReleases rejects incomplete or unsafe configuration before serving requests.
func LoadClientReleases(getenv func(string) string) (ClientReleases, error) {
	releases := make(ClientReleases)
	for _, platform := range []string{"windows", "macos"} {
		prefix := "RELEASE_" + strings.ToUpper(platform) + "_"
		version, address, notes := strings.TrimSpace(getenv(prefix+"VERSION")), strings.TrimSpace(getenv(prefix+"URL")), strings.TrimSpace(getenv(prefix+"NOTES"))
		if version == "" && address == "" && notes == "" {
			continue
		}
		parsed, err := url.Parse(address)
		if !clientVersionPattern.MatchString(version) || err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || strings.ContainsAny(address, "\r\n\t") || len(address) > 2048 || len(notes) > 2000 {
			return nil, fmt.Errorf("invalid %s client release configuration", platform)
		}
		releases[platform] = ClientRelease{version, address, notes}
	}
	return releases, nil
}

func clientReleaseHandler(releases ClientReleases) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		platform := r.URL.Query().Get("platform")
		if platform != "windows" && platform != "macos" {
			http.Error(w, "invalid platform", http.StatusBadRequest)
			return
		}
		release, ok := releases[platform]
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, release)
	}
}
