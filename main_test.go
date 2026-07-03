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

func TestRegionBoundsUsesProvincePrefixAndLimit(t *testing.T) {
	start, end, err := regionBounds("01", 200000)
	if err != nil {
		t.Fatalf("regionBounds returned error: %v", err)
	}
	cfg := config{sbdWidth: 8}

	if got := cfg.formatSBD(start); got != "01000001" {
		t.Fatalf("start = %q, want %q", got, "01000001")
	}
	if got := cfg.formatSBD(end); got != "01200000" {
		t.Fatalf("end = %q, want %q", got, "01200000")
	}
}

func TestFindEmptyStreakStop(t *testing.T) {
	records := map[int]checkpoint{
		1: {SBD: 1, Status: "found"},
		2: {SBD: 2, Status: "empty"},
		3: {SBD: 3, Status: "empty"},
		4: {SBD: 4, Status: "found"},
		5: {SBD: 5, Status: "empty"},
		6: {SBD: 6, Status: "empty"},
		7: {SBD: 7, Status: "empty"},
	}

	stopAt, ok := findEmptyStreakStop(records, 1, 10, 3)
	if !ok {
		t.Fatal("findEmptyStreakStop did not stop")
	}
	if stopAt != 7 {
		t.Fatalf("stopAt = %d, want %d", stopAt, 7)
	}
}

func TestFindEmptyStreakStopWaitsForContiguousCheckpoint(t *testing.T) {
	records := map[int]checkpoint{
		1: {SBD: 1, Status: "empty"},
		3: {SBD: 3, Status: "empty"},
		4: {SBD: 4, Status: "empty"},
	}

	if stopAt, ok := findEmptyStreakStop(records, 1, 4, 3); ok {
		t.Fatalf("stopped at %d despite missing checkpoint record", stopAt)
	}
}

func TestSlugifyFilenameRemovesVietnameseMarks(t *testing.T) {
	tests := map[string]string{
		"Thành phố Hồ Chí Minh": "thanh-pho-ho-chi-minh",
		"Tỉnh Đắk Lắk":          "tinh-dak-lak",
	}

	for input, want := range tests {
		if got := slugifyFilename(input); got != want {
			t.Fatalf("slugifyFilename(%q) = %q, want %q", input, got, want)
		}
	}
}
