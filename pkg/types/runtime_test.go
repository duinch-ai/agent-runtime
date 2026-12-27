package types

import (
	"testing"
	"time"
)

func TestFormatResetTimeRoundsUpNonZeroSeconds(t *testing.T) {
	origLocal := time.Local
	time.Local = time.FixedZone("ICT", 7*3600)
	defer func() { time.Local = origLocal }()

	if got := FormatResetTime(0); got != "" {
		t.Fatalf("FormatResetTime(0) = %q, want empty", got)
	}

	exact := time.Date(2026, 12, 6, 22, 54, 0, 0, time.Local)
	if got, want := FormatResetTime(exact.Unix()), "6 Dec, 22:54"; got != want {
		t.Fatalf("FormatResetTime(exact) = %q, want %q", got, want)
	}

	oneSec := time.Date(2026, 12, 6, 22, 54, 1, 0, time.Local)
	if got, want := FormatResetTime(oneSec.Unix()), "6 Dec, 22:55"; got != want {
		t.Fatalf("FormatResetTime(oneSec) = %q, want %q", got, want)
	}

	fortyFourSec := time.Date(2026, 12, 6, 22, 54, 44, 0, time.Local)
	if got, want := FormatResetTime(fortyFourSec.Unix()), "6 Dec, 22:55"; got != want {
		t.Fatalf("FormatResetTime(44s) = %q, want %q", got, want)
	}

	rollover := time.Date(2026, 12, 6, 23, 59, 30, 0, time.Local)
	if got, want := FormatResetTime(rollover.Unix()), "7 Dec, 00:00"; got != want {
		t.Fatalf("FormatResetTime(rollover) = %q, want %q", got, want)
	}
}
