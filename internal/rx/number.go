package rx

import (
	"fmt"
	"strconv"
	"strings"
)

// Numbers on a prescription are where a handwritten slip goes wrong: ".5 mg"
// read as "5 mg", "5.0 mg" read as "50 mg", "1,5" meaning one and a half in one
// country and fifteen in another. Every number the doctor types passes through
// one parser here, and every number the tool prints comes out of one formatter
// here, so a value the tool writes into a form always reads back as itself.

// maxMilli caps a decimal at one million, far above any strength or dose.
const maxMilli = 1_000_000 * 1000

// ParseDecimal reads a non-negative decimal with at most three decimal places
// and returns it in thousandths. A comma is accepted only as a well-formed
// thousands separator, in either international (100,000) or Indian (1,00,000)
// grouping. Anything else that contains a comma is refused with the text that
// was typed, because guessing whether "1,5" means 1.5 or 15 is exactly the
// misreading this tool exists to prevent. A missing leading zero (".5") is
// accepted and printed back with one ("0.5").
func ParseDecimal(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("a number is needed")
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%q has more than one decimal point", raw)
	}
	if strings.Contains(frac, ",") {
		return 0, fmt.Errorf("%q has a comma after the decimal point; type the number without it", raw)
	}
	if hasPoint && frac == "" {
		return 0, fmt.Errorf("%q ends in a decimal point; type the digits after it, or leave the point out", raw)
	}
	if len(frac) > 3 {
		return 0, fmt.Errorf("%q has more than three decimal places", raw)
	}
	digits, err := ungroup(whole, raw)
	if err != nil {
		return 0, err
	}
	if digits == "" {
		digits = "0"
	}
	for _, c := range digits + frac {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%q is not a number: only digits, one decimal point and thousands commas are allowed", raw)
		}
	}
	if len(digits) > 7 {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	w, _ := strconv.ParseInt(digits, 10, 64)
	f := int64(0)
	if frac != "" {
		f, _ = strconv.ParseInt((frac + "00")[:3], 10, 64)
	}
	v := w*1000 + f
	if v > maxMilli {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	return v, nil
}

// ungroup removes thousands commas from the whole-number part, but only when
// they are placed as international or Indian grouping places them.
func ungroup(whole, raw string) (string, error) {
	if !strings.Contains(whole, ",") {
		return whole, nil
	}
	groups := strings.Split(whole, ",")
	bad := fmt.Errorf("%q has a comma that is not a thousands separator (1,000 or 1,00,000); if you meant a decimal, use a point: %s", raw, strings.Replace(raw, ",", ".", 1))
	if groups[0] == "" || len(groups[0]) > 3 {
		return "", bad
	}
	last := groups[len(groups)-1]
	if len(last) != 3 {
		return "", bad
	}
	middle := groups[1 : len(groups)-1]
	international, indian := true, true
	for _, g := range middle {
		if len(g) != 3 {
			international = false
		}
		if len(g) != 2 {
			indian = false
		}
	}
	if len(groups[0]) == 3 && len(middle) > 0 {
		indian = false // Indian grouping leads with one or two digits once it has a lakh group
	}
	if !international && !indian {
		return "", bad
	}
	return strings.Join(groups, ""), nil
}

// FormatMilli prints thousandths with a leading zero, no trailing zeros and
// international thousands commas: 500 -> "0.5", 5000 -> "5", 1000000 -> "1,000".
func FormatMilli(v int64) string {
	whole, frac := v/1000, v%1000
	s := groupThousands(whole)
	if frac == 0 {
		return s
	}
	return s + "." + strings.TrimRight(fmt.Sprintf("%03d", frac), "0")
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ParseCount reads a whole number of tablets, days or times a day. The same
// comma rule as ParseDecimal applies; a decimal point is refused.
func ParseCount(raw string, max int) (int, error) {
	if strings.Contains(raw, ".") {
		return 0, fmt.Errorf("%q must be a whole number", raw)
	}
	v, err := ParseDecimal(raw)
	if err != nil {
		return 0, err
	}
	n := int(v / 1000)
	if n > max {
		return 0, fmt.Errorf("%q is more than %s", raw, groupThousands(int64(max)))
	}
	return n, nil
}

var ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
	"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
var tens = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}

// Words spells a whole quantity out, as a cheque does, so a pharmacist reads
// "30 (thirty)" and a stray extra zero cannot pass unnoticed.
func Words(n int) string {
	if n < 0 || n >= 1_000_000 {
		return strconv.Itoa(n)
	}
	if n < 20 {
		return ones[n]
	}
	if n < 100 {
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + ones[n%10]
	}
	if n < 1000 {
		s := ones[n/100] + " hundred"
		if n%100 != 0 {
			s += " " + Words(n%100)
		}
		return s
	}
	s := Words(n/1000) + " thousand"
	if n%1000 != 0 {
		s += " " + Words(n%1000)
	}
	return s
}
