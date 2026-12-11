package connections

import "testing"

// Deployed, a Jira URL that names this machine or a private network is refused
// before the server ever fetches it. Not parallel: it flips a package setting.
func TestDeployedServerRefusesInternalJiraHosts(t *testing.T) {
	RefuseInternalJiraHosts = true
	t.Cleanup(func() { RefuseInternalJiraHosts = false })

	refused := []string{
		"http://localhost:8080",
		"https://localhost.",
		"http://127.0.0.1:5432",
		"https://[::1]",
		"https://[::ffff:127.0.0.1]",
		"https://10.0.0.5",
		"https://192.168.1.1",
		"https://169.254.169.254",
		"https://0.0.0.0",
		"https://api.localhost",
	}
	for _, raw := range refused {
		if _, err := ValidateJiraBaseURL(raw); err == nil {
			t.Errorf("ValidateJiraBaseURL(%q) = nil error, want refused", raw)
		}
	}
	if got, err := ValidateJiraBaseURL("https://acme.atlassian.net/"); err != nil || got != "https://acme.atlassian.net" {
		t.Errorf("public site: got %q, %v; want https://acme.atlassian.net, nil", got, err)
	}
}

// Locally the exemption stays, so dev servers and httptest fakes still work.
func TestLocalServerKeepsLoopbackJiraHosts(t *testing.T) {
	if _, err := ValidateJiraBaseURL("http://127.0.0.1:9999"); err != nil {
		t.Errorf("loopback refused locally: %v", err)
	}
}
