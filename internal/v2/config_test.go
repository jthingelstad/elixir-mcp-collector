package v2

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Each /config read is the whole contract, not a patch on the last one.
// LoadConfig used to decode into the config it already held, so a field
// the hub stopped sending kept its old value and a platform row removed
// from `update` stayed named (rule 2: every field must survive the hub
// dropping it).
func TestV2ConfigRefreshForgetsWhatTheHubDropped(t *testing.T) {
	configs := []string{
		`{"pacing_ms":900,"breaker":{"threshold_403":2,"cooldown_s":30},"overflow_bytes":250000,
			"submit_retry":{"max_attempts":2,"timeout_s":5,"backoff_ms":100,"retry_statuses":[429]},
			"min_client_version":"3.0.1","gateway":{"name":"t","channel":"bulk","status":"active"},
			"update":{"go-linux-amd64":{"version":"3.0.9","sha256":"aa","url":"https://example.invalid/a"},
				"go-darwin-arm64":{"version":"3.0.9","sha256":"bb","url":"https://example.invalid/b"}}}`,
		`{"breaker":{},"submit_retry":{"max_attempts":2},
			"gateway":{"name":"t","channel":"bulk","status":"active"},
			"update":{"go-darwin-arm64":{"version":"3.0.9","sha256":"bb","url":"https://example.invalid/b"}}}`,
	}
	served := 0
	door := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(configs[min(served, len(configs)-1)]))
		served++
	}))
	defer door.Close()
	c := testClient(door.URL, nil)
	if err := c.LoadConfig(false); err != nil {
		t.Fatal(err)
	}
	if !c.retryableSubmitStatus(429) || c.cfg.MinClientVersion != "3.0.1" || len(c.cfg.Update) != 2 || c.cfg.PacingMS != 900 {
		t.Fatalf("precondition: the first config is held as served: %+v", c.cfg)
	}
	if err := c.LoadConfig(false); err != nil {
		t.Fatal(err)
	}
	if c.retryableSubmitStatus(429) {
		t.Fatalf("retry_statuses outlived the hub dropping it: %v", c.cfg.SubmitRetry.RetryStatuses)
	}
	if c.cfg.MinClientVersion != "" {
		t.Fatalf("min_client_version outlived the hub dropping it: %q", c.cfg.MinClientVersion)
	}
	if _, ok := c.cfg.Update["go-linux-amd64"]; ok || len(c.cfg.Update) != 1 {
		t.Fatalf("a removed update row is still named: %+v", c.cfg.Update)
	}
	if c.cfg.SubmitRetry.TimeoutS != 0 || c.cfg.SubmitRetry.BackoffMS != 0 || c.cfg.Breaker.Threshold403 != 0 {
		t.Fatalf("dropped numbers kept their old values: %+v", c.cfg)
	}
	// Where 0 would be wrong the defaults stand in, as on a first read.
	if c.cfg.PacingMS != defaultPacingMS || c.cfg.OverflowBytes != defaultOverflowBytes {
		t.Fatalf("pacing=%d overflow=%d, want the defaults", c.cfg.PacingMS, c.cfg.OverflowBytes)
	}
}

// A refused or unreadable /config leaves the last good one in force.
func TestV2FailedConfigRefreshKeepsTheLastGoodConfig(t *testing.T) {
	answers := []struct {
		status int
		body   string
	}{
		{200, `{"pacing_ms":900,"min_client_version":"3.0.1","submit_retry":{"retry_statuses":[429]}}`},
		{503, `{"pacing_ms":1,"min_client_version":"9.9.9"}`},
		{200, `{"pacing_ms":2,"min_client_version":`},
	}
	served := 0
	door := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := answers[served]
		served++
		w.WriteHeader(a.status)
		_, _ = w.Write([]byte(a.body))
	}))
	defer door.Close()
	c := testClient(door.URL, nil)
	if err := c.LoadConfig(false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := c.LoadConfig(false); err == nil {
			t.Fatal("a refused or malformed config is an error")
		}
		if c.cfg.PacingMS != 900 || c.cfg.MinClientVersion != "3.0.1" || !c.retryableSubmitStatus(429) {
			t.Fatalf("a failed refresh changed the config in force: %+v", c.cfg)
		}
	}
}
