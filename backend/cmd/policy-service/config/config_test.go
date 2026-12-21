package policyServiceConfig

import "testing"

func TestValidate(t *testing.T) {
	tests := []struct {
		name                       string
		interval, timeout, closeAt int
		wantErr                    bool
	}{
		{name: "base.yaml", interval: Current.Bundle.RebuildIntervalSecs, timeout: Current.Bundle.RebuildTimeoutSecs, closeAt: Current.Bundle.FailClosedAfterSecs},
		{name: "no interval", interval: 0, timeout: 30, closeAt: 300, wantErr: true},
		{name: "no timeout", interval: 5, timeout: 0, closeAt: 300, wantErr: true},
		{name: "timeout at the limit", interval: 5, timeout: 300, closeAt: 300, wantErr: true},
		{name: "timeout past the limit", interval: 5, timeout: 400, closeAt: 300, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c Config
			c.Bundle.RebuildIntervalSecs, c.Bundle.RebuildTimeoutSecs, c.Bundle.FailClosedAfterSecs = tt.interval, tt.timeout, tt.closeAt
			if err := c.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

func TestStandaloneRequiresTrustDomain(t *testing.T) {
	var cfg Config
	cfg.Bundle.RebuildIntervalSecs, cfg.Bundle.RebuildTimeoutSecs, cfg.Bundle.FailClosedAfterSecs = 5, 30, 300
	cfg.Bundle.Standalone = true
	if cfg.Validate() == nil {
		t.Fatal("accepted standalone mode without a trust domain")
	}
	cfg.Bundle.TrustDomain = "workloads.example"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
