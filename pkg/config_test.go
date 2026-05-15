package config

import (
	"testing"
)

func TestGetEnvInt_FallsBackOnUnset(t *testing.T) {
	t.Setenv("UNSET_TEST_VAR_X", "")
	if got := getEnvInt("UNSET_TEST_VAR_X", 42); got != 42 {
		t.Fatalf("unset var: got %d, want fallback 42", got)
	}
}

func TestGetEnvInt_FallsBackOnGarbage(t *testing.T) {
	t.Setenv("GARBAGE_TEST_VAR", "not-an-int")
	if got := getEnvInt("GARBAGE_TEST_VAR", 7); got != 7 {
		t.Fatalf("garbage var: got %d, want fallback 7", got)
	}
}

func TestGetEnvInt_FallsBackOnNegative(t *testing.T) {
	t.Setenv("NEG_TEST_VAR", "-5")
	if got := getEnvInt("NEG_TEST_VAR", 10); got != 10 {
		t.Fatalf("negative var: got %d, want fallback 10", got)
	}
}

func TestGetEnvInt_ParsesPositive(t *testing.T) {
	t.Setenv("POS_TEST_VAR", "123")
	if got := getEnvInt("POS_TEST_VAR", 0); got != 123 {
		t.Fatalf("positive var: got %d, want 123", got)
	}
}

func TestGetEnvInt_ZeroIsAccepted(t *testing.T) {
	// 0 is a valid value (e.g. "no statement timeout"). It must NOT trigger
	// the negative-value fallback path.
	t.Setenv("ZERO_TEST_VAR", "0")
	if got := getEnvInt("ZERO_TEST_VAR", 99); got != 0 {
		t.Fatalf("zero var: got %d, want 0", got)
	}
}
