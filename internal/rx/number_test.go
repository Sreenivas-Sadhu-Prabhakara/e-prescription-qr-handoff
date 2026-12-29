package rx

import (
	"strings"
	"testing"
)

// Hazard: a typed number read as a different number (".5" as 5, "1,5" as 15).
func TestParseDecimalAcceptsWellFormedNumbers(t *testing.T) {
	cases := map[string]int64{
		"500":       500_000,
		"0.5":       500,
		".5":        500, // leading zero missing: accepted, printed back as 0.5
		"5.0":       5000,
		"2.25":      2250,
		"0.125":     125,
		"1,000":     1_000_000,
		"100,000":   100_000_000,
		"1,00,000":  100_000_000, // Indian grouping
		"10,00,000": 1_000_000_000,
		" 250 ":     250_000,
	}
	for in, want := range cases {
		got, err := ParseDecimal(in)
		if err != nil || got != want {
			t.Errorf("ParseDecimal(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestParseDecimalRefusesAmbiguousCommasAndJunk(t *testing.T) {
	for _, in := range []string{"1,5", "0,5", "80,50", "1,00,00", "12,3456", ",500", "1,0000", "123,45,678",
		"", "abc", "5 mg", "-1", "1.2.3", "1.", "0.0005", "1.5,0", "+5", "100000000"} {
		if _, err := ParseDecimal(in); err == nil {
			t.Errorf("ParseDecimal(%q) accepted", in)
		}
	}
	_, err := ParseDecimal("1,5")
	if err == nil || !strings.Contains(err.Error(), `"1,5"`) || !strings.Contains(err.Error(), "1.5") {
		t.Fatalf("the message should quote what was typed and suggest the point: %v", err)
	}
}

func TestFormatMilliHasLeadingZeroAndNoTrailingZero(t *testing.T) {
	cases := map[int64]string{500: "0.5", 5000: "5", 2250: "2.25", 125: "0.125", 1_000_000: "1,000", 1_234_500: "1,234.5", 100_000_000: "100,000"}
	for in, want := range cases {
		if got := FormatMilli(in); got != want {
			t.Errorf("FormatMilli(%d) = %q, want %q", in, got, want)
		}
	}
}

// Trap 25: every value the tool writes into an input must read back as itself.
func TestFormattedNumbersRoundTripThroughTheParser(t *testing.T) {
	for _, v := range []int64{1, 500, 999, 1000, 5000, 1_000_000, 1_234_567, 999_999_999} {
		back, err := ParseDecimal(FormatMilli(v))
		if err != nil || back != v {
			t.Errorf("%d -> %q -> %d, %v", v, FormatMilli(v), back, err)
		}
	}
}

func TestParseCount(t *testing.T) {
	if n, err := ParseCount("1,000", 100000); err != nil || n != 1000 {
		t.Fatalf("1,000 -> %d %v", n, err)
	}
	for _, in := range []string{"1.5", "10.0", "", "3,0", "200"} {
		if _, err := ParseCount(in, 100); err == nil {
			t.Errorf("ParseCount(%q) accepted", in)
		}
	}
}

func TestWords(t *testing.T) {
	cases := map[int]string{0: "zero", 7: "seven", 15: "fifteen", 30: "thirty", 21: "twenty-one", 100: "one hundred",
		110: "one hundred ten", 1000: "one thousand", 1250: "one thousand two hundred fifty", 90000: "ninety thousand"}
	for in, want := range cases {
		if got := Words(in); got != want {
			t.Errorf("Words(%d) = %q, want %q", in, got, want)
		}
	}
}
