package main

import "testing"

func TestSBDFlagParsesLeadingZeroAsDecimal(t *testing.T) {
	value := newSBDFlag(defaultStartSBD)

	if err := value.Set("01129173"); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	if value.value != 1129173 {
		t.Fatalf("value = %d, want %d", value.value, 1129173)
	}
	if value.width != 8 {
		t.Fatalf("width = %d, want %d", value.width, 8)
	}
	if got := value.String(); got != "01129173" {
		t.Fatalf("String() = %q, want %q", got, "01129173")
	}
}

func TestConfigFormatSBDPadsToConfiguredWidth(t *testing.T) {
	cfg := config{sbdWidth: 8}

	if got := cfg.formatSBD(1000001); got != "01000001" {
		t.Fatalf("formatSBD() = %q, want %q", got, "01000001")
	}
}

func TestSBDFlagRejectsNonDigits(t *testing.T) {
	value := newSBDFlag(defaultStartSBD)

	if err := value.Set("01129a73"); err == nil {
		t.Fatal("Set accepted non-digit SBD")
	}
}
