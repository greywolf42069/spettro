package config

import "testing"

func TestOracleDefaultsFromConfig(t *testing.T) {
	def := Default()
	if def.OracleMaxOutputTokens != 300 {
		t.Errorf("OracleMaxOutputTokens default = %d, want 300", def.OracleMaxOutputTokens)
	}
	if def.OracleMaxDeltaChars != 1000 {
		t.Errorf("OracleMaxDeltaChars default = %d, want 1000", def.OracleMaxDeltaChars)
	}
}

func TestOracleDefaultsApplyFromNormalize(t *testing.T) {
	// Zero values from an old config should get defaults via normalize.
	cfg, changed := normalize(UserConfig{
		ActiveProvider: "openai-compatible",
	})
	if !changed {
		t.Fatal("normalize should flag change when applying oracle defaults")
	}
	if cfg.OracleMaxOutputTokens != 300 {
		t.Errorf("normalize OracleMaxOutputTokens = %d, want 300", cfg.OracleMaxOutputTokens)
	}
	if cfg.OracleMaxDeltaChars != 1000 {
		t.Errorf("normalize OracleMaxDeltaChars = %d, want 1000", cfg.OracleMaxDeltaChars)
	}
}

func TestOracleExplicitConfigPreserved(t *testing.T) {
	cfg, changed := normalize(UserConfig{
		ActiveProvider:          "openai-compatible",
		ActiveModel:             "gpt-5-mini",
		Permission:              PermissionAskFirst,
		AutoCompactEnabled:      true,
		AutoCompactThresholdPct: 85,
		AutoCompactMaxFailures:  3,
		GoalShellTimeoutSec:     600,
		GoalNoProgressLimit:     3,
		OracleMaxOutputTokens:   500,
		OracleMaxDeltaChars:     2000,
		APIKeys:                 map[string]string{"openai-compatible": ""},
	})
	if changed {
		t.Fatal("normalize should not flag change when oracle values are already set")
	}
	if cfg.OracleMaxOutputTokens != 500 {
		t.Errorf("OracleMaxOutputTokens = %d, want 500", cfg.OracleMaxOutputTokens)
	}
	if cfg.OracleMaxDeltaChars != 2000 {
		t.Errorf("OracleMaxDeltaChars = %d, want 2000", cfg.OracleMaxDeltaChars)
	}
}
