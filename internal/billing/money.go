// Package billing holds every rule the tool applies: the VAT split of a
// VAT-inclusive menu price, the senior citizen and PWD discount taken on the
// VAT-exclusive price, the service charge, sequential invoice numbering and
// the daily sales book. It is pure: no files, no clock, no network.
//
// All money is integer centavos. A peso amount never passes through a binary
// float, so ₱112.00 split at 12% VAT is exactly ₱100.00 + ₱12.00 every time.
package billing

import (
	"fmt"
	"strconv"
	"strings"
)

// Centavos is an amount of Philippine money in centavos (1/100 peso).
type Centavos int64

// MaxAmount bounds any single amount the tool accepts: ₱10,000,000.00. A
// restaurant bill above that is a typing mistake, and the bound keeps every
// multiplication below well inside int64.
const MaxAmount Centavos = 1_000_000_000

// ParsePeso reads a peso amount the way a cashier types it: "112", "112.5",
// "1,234.50", "₱1,234.50" or "PHP 99". More than two decimal places, a
// negative sign or anything that is not a number is refused rather than
// rounded, because a mistyped price should be caught at the counter.
func ParsePeso(raw string) (Centavos, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "₱")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "PHP"), "Php")
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if hasDot && (len(frac) == 0 || len(frac) > 2) {
		return 0, fmt.Errorf("%q: give at most two decimal places", raw)
	}
	for _, part := range []string{whole, frac} {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, fmt.Errorf("%q is not an amount", raw)
			}
		}
	}
	if len(whole) > 12 {
		return 0, fmt.Errorf("%q is larger than this tool accepts", raw)
	}
	pesos, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", raw)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	cents, _ := strconv.ParseInt(frac, 10, 64)
	out := Centavos(pesos*100 + cents)
	if out > MaxAmount {
		return 0, fmt.Errorf("%q is larger than this tool accepts", raw)
	}
	return out, nil
}

// String formats as pesos with thousands separators: 123456 -> "1,234.56".
func (c Centavos) String() string {
	sign := ""
	v := int64(c)
	if v < 0 {
		sign = "-"
		v = -v
	}
	digits := strconv.FormatInt(v/100, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s%s.%02d", sign, b.String(), v%100)
}

// Plain formats without separators, for CSV: 123456 -> "1234.56".
func (c Centavos) Plain() string {
	sign := ""
	v := int64(c)
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// BPS is a rate in basis points: 1200 is 12%, 2000 is 20%.
type BPS int64

// MaxRate is 100%. No rate this tool handles can exceed it.
const MaxRate BPS = 10000

// String formats a rate as a percentage: 1200 -> "12%", 1050 -> "10.5%".
func (r BPS) String() string {
	s := strconv.FormatInt(int64(r)/100, 10)
	if rem := int64(r) % 100; rem != 0 {
		s += strings.TrimRight(fmt.Sprintf(".%02d", rem), "0")
	}
	return s + "%"
}

// ParseRate reads a percentage such as "12", "12.5" or "12%" into basis
// points. At most two decimal places; never negative; never above 100.
func ParseRate(raw string) (BPS, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	whole, frac, hasDot := strings.Cut(s, ".")
	if s == "" || (hasDot && (len(frac) == 0 || len(frac) > 2)) {
		return 0, fmt.Errorf("%q is not a percentage with at most two decimals", raw)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, err1 := strconv.ParseUint(whole, 10, 16)
	f, err2 := strconv.ParseUint(frac, 10, 8)
	if err1 != nil || err2 != nil {
		return 0, fmt.Errorf("%q is not a percentage", raw)
	}
	out := BPS(w*100 + f)
	if out > MaxRate {
		return 0, fmt.Errorf("%q is more than 100%%", raw)
	}
	return out, nil
}

// mulDivHalfUp returns a*num/den rounded half away from zero, for a >= 0.
// It is the only rounding in the package.
func mulDivHalfUp(a Centavos, num, den int64) Centavos {
	if den <= 0 {
		panic("billing: non-positive denominator")
	}
	p := int64(a) * num
	return Centavos((p + den/2) / den)
}

// Percent returns rate of a, rounded half-up to the centavo.
func Percent(a Centavos, rate BPS) Centavos {
	return mulDivHalfUp(a, int64(rate), int64(MaxRate))
}

// NetOfVAT strips VAT out of a VAT-inclusive amount, rounded half-up:
// NetOfVAT(11200, 1200) = 10000. The VAT is then the difference, so net + VAT
// always adds back to exactly the amount charged.
func NetOfVAT(inclusive Centavos, rate BPS) Centavos {
	return mulDivHalfUp(inclusive, int64(MaxRate), int64(MaxRate+rate))
}

// split shares total over n parts as evenly as integer centavos allow; the
// first total%n parts carry one centavo more, so the parts always add back to
// exactly total.
func split(total Centavos, n int) []Centavos {
	out := make([]Centavos, n)
	if n == 0 {
		return out
	}
	base, rem := int64(total)/int64(n), int64(total)%int64(n)
	for i := range out {
		out[i] = Centavos(base)
		if int64(i) < rem {
			out[i]++
		}
	}
	return out
}
