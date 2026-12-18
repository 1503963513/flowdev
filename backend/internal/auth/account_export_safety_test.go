package auth

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestImportedCredentialsAreSafeToExportWithoutChangingLoginData(t *testing.T) {
	for _, name := range []string{"=alice", "+alice", "-alice", "@alice"} {
		if _, err := parseAccountCSV("username,display_name\n" + name + ",Name\n"); err == nil {
			t.Fatalf("expected unsafe login name %q to be rejected", name)
		}
	}
	if _, err := parseAccountCSV("username,display_name\n张三,Name\n"); err != nil {
		t.Fatalf("normal non-ASCII login name rejected: %v", err)
	}
	for i := 0; i < 500; i++ {
		password, err := randomTemporaryPassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(password) != passwordLength || strings.ContainsAny(password[:1], "=+-@") {
			t.Fatal("temporary password has an unsafe CSV prefix")
		}
	}
}

func TestLoginFailureTrackingBoundAndExpiry(t *testing.T) {
	now := time.Now()
	h := &handler{store: &fakeStore{password: "valid password"}, failures: make(map[string]failure)}
	for i := 0; i < maxTrackedLogins; i++ {
		h.failures[fmt.Sprintf("user%d", i)] = failure{attempts: 1, last: now}
	}
	request := `{"username":"new-user","password":"wrong"}`
	if got := call(http.HandlerFunc(h.login), "POST", "/api/v1/auth/login", request, "").Code; got != http.StatusTooManyRequests {
		t.Fatalf("full tracker returned %d", got)
	}
	if len(h.failures) != maxTrackedLogins {
		t.Fatalf("tracker grew to %d entries", len(h.failures))
	}
	h.failures["user0"] = failure{attempts: 1, last: now.Add(-2 * loginFailureTTL)}
	if got := call(http.HandlerFunc(h.login), "POST", "/api/v1/auth/login", request, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("expired entry did not free capacity: %d", got)
	}
	if len(h.failures) != maxTrackedLogins {
		t.Fatalf("unexpected tracker size %d", len(h.failures))
	}
}
