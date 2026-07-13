package provider

import "testing"

func TestResolveBudgetTokensZeroFallsBackToMaxTokens(t *testing.T) {
	got := resolveBudgetTokens(Request{BudgetTokens: 0, MaxTokens: 300})
	if got != 300 {
		t.Fatalf("resolveBudgetTokens(0, 300) = %d, want 300", got)
	}
}

func TestResolveBudgetTokensNegativeSkipsValidation(t *testing.T) {
	got := resolveBudgetTokens(Request{BudgetTokens: -1, MaxTokens: 300})
	if got != 0 {
		t.Fatalf("resolveBudgetTokens(-1, 300) = %d, want 0", got)
	}
}

func TestResolveBudgetTokensPositiveOverrides(t *testing.T) {
	got := resolveBudgetTokens(Request{BudgetTokens: 5000, MaxTokens: 300})
	if got != 5000 {
		t.Fatalf("resolveBudgetTokens(5000, 300) = %d, want 5000", got)
	}
}

func TestResolveBudgetTokensZeroMaxTokensStillPassesThrough(t *testing.T) {
	// BudgetTokens=0, MaxTokens=0 → 0 → Validate(0) skips.
	got := resolveBudgetTokens(Request{BudgetTokens: 0, MaxTokens: 0})
	if got != 0 {
		t.Fatalf("resolveBudgetTokens(0, 0) = %d, want 0", got)
	}
}
