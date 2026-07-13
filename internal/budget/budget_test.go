package budget

import (
	"strings"
	"testing"
)

func TestValidatePassesWithinBudget(t *testing.T) {
	if err := Validate(100, "hello world"); err != nil {
		t.Fatalf("short prompt should pass budget=100: %v", err)
	}
}

func TestValidateFailsWhenExceeded(t *testing.T) {
	if err := Validate(10, strings.Repeat("x", 80)); err == nil {
		t.Fatal("expected budget exceeded error")
	}
}

func TestValidateSkipsWhenZeroOrNegative(t *testing.T) {
	if err := Validate(0, strings.Repeat("x", 9999)); err != nil {
		t.Fatalf("Validate(0) should skip: %v", err)
	}
	if err := Validate(-1, strings.Repeat("x", 9999)); err != nil {
		t.Fatalf("Validate(-1) should skip: %v", err)
	}
}
