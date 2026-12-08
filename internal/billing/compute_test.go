package billing

import (
	"math/rand"
	"strings"
	"testing"
)

func peso(t *testing.T, s string) Centavos {
	t.Helper()
	c, err := ParsePeso(s)
	if err != nil {
		t.Fatalf("ParsePeso(%q): %v", s, err)
	}
	return c
}

func mustCompute(t *testing.T, b Bill, p Params) Result {
	t.Helper()
	r, err := Compute(b, p)
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	return r
}

func eq(t *testing.T, name string, got, want Centavos) {
	t.Helper()
	if got != want {
		t.Errorf("%s = ₱%s, want ₱%s", name, got, want)
	}
}

// The textbook case: a senior alone orders a ₱112 meal at a VAT-registered
// restaurant. VAT out first (₱100), then 20% off that (₱20): pays ₱80.
func TestSeniorAloneVATRegistered(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Senior, Name: "Lola Nena", IDNo: "OSCA-1"}},
		Lines:  []Line{{Description: "Kare-kare meal", Qty: 1, UnitPrice: peso(t, "112")}},
	}, DefaultParams())
	eq(t, "gross", r.Gross, 11200)
	eq(t, "VAT-exempt sales", r.VATExemptSales, 10000)
	eq(t, "VAT exempted", r.VATExempted, 1200)
	eq(t, "senior discount", r.SeniorDiscount, 2000)
	eq(t, "VATable sales", r.VATableSales, 0)
	eq(t, "VAT", r.VAT, 0)
	eq(t, "amount due", r.AmountDue, 8000)
}

// A table of four shares a ₱1,120 order; one is a senior. Only the senior's
// quarter (₱280) is VAT-exempt and discounted.
func TestGroupMealSeniorShare(t *testing.T) {
	bill := Bill{
		Diners: []Diner{{Kind: Senior}, {Kind: Regular}, {Kind: Regular}, {Kind: Regular}},
		Lines: []Line{
			{Description: "Lechon kawali platter", Qty: 1, UnitPrice: peso(t, "560")},
			{Description: "Pancit bilao", Qty: 1, UnitPrice: peso(t, "560")},
		},
	}
	r := mustCompute(t, bill, DefaultParams())
	eq(t, "senior share", r.Shares[0].Gross, 28000)
	eq(t, "senior base", r.Shares[0].Base, 25000)
	eq(t, "senior discount", r.SeniorDiscount, 5000)
	eq(t, "regular part", r.RegularGross, 84000)
	eq(t, "VATable sales", r.VATableSales, 75000)
	eq(t, "VAT", r.VAT, 9000)
	eq(t, "amount due", r.AmountDue, 104000)

	p := DefaultParams()
	p.ServiceChargeRate = 1000
	r = mustCompute(t, bill, p)
	eq(t, "service charge base (before discount)", r.ServiceChargeBase, 100000)
	eq(t, "service charge", r.ServiceCharge, 10000)
	eq(t, "amount due with service charge", r.AmountDue, 114000)

	p.ServiceChargeBase = SCBaseAfterDiscount
	r = mustCompute(t, bill, p)
	eq(t, "service charge base (after discount)", r.ServiceChargeBase, 95000)
	eq(t, "service charge", r.ServiceCharge, 9500)

	p.ServiceChargeVAT = true
	r = mustCompute(t, bill, p)
	eq(t, "VAT on service charge", r.ServiceChargeVAT, 1140)
	eq(t, "amount due", r.AmountDue, 104000+9500+1140)
}

func TestOwnOrdersAndNotForDiscount(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: PWD}, {Kind: Regular}},
		Lines: []Line{
			{Description: "Sinigang", Qty: 1, UnitPrice: peso(t, "224"), Diner: 1},
			{Description: "Sisig", Qty: 1, UnitPrice: peso(t, "336"), Diner: 2},
			{Description: "Take-home ensaymada box", Qty: 1, UnitPrice: peso(t, "112"), Diner: 1, NotForDiscount: true},
		},
	}, DefaultParams())
	eq(t, "PWD share", r.Shares[0].Gross, 22400)
	eq(t, "PWD discount", r.PWDDiscount, 4000)
	eq(t, "senior discount", r.SeniorDiscount, 0)
	eq(t, "regular part", r.RegularGross, 33600+11200)
	eq(t, "amount due", r.AmountDue, 16000+33600+11200)
}

func TestNonVATSeller(t *testing.T) {
	p := DefaultParams()
	p.VATRegistered = false
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Senior}, {Kind: Regular}},
		Lines:  []Line{{Description: "Silog x2", Qty: 2, UnitPrice: peso(t, "100")}},
	}, p)
	eq(t, "VAT", r.VAT, 0)
	eq(t, "VAT exempted", r.VATExempted, 0)
	eq(t, "non-VAT sales", r.NonVATSales, 20000)
	eq(t, "senior discount", r.SeniorDiscount, 2000)
	eq(t, "amount due", r.AmountDue, 18000)
	if len(r.WrongWays) != 0 {
		t.Errorf("a non-VAT seller has no VAT to get wrong, got %v", r.WrongWays)
	}
}

// ₱100 does not divide by 1.12: every step rounds half-up to the centavo and
// the parts still add back exactly.
func TestRoundingAddsBack(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Senior}},
		Lines:  []Line{{Description: "Halo-halo", Qty: 1, UnitPrice: peso(t, "100")}},
	}, DefaultParams())
	eq(t, "base", r.VATExemptSales, 8929)
	eq(t, "VAT exempted", r.VATExempted, 1071)
	eq(t, "discount", r.SeniorDiscount, 1786)
	eq(t, "amount due", r.AmountDue, 7143)
}

func TestSharedSplitRemainder(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Regular}, {Kind: Senior}, {Kind: Regular}},
		Lines:  []Line{{Description: "Cake", Qty: 1, UnitPrice: peso(t, "100")}},
	}, DefaultParams())
	got := []Centavos{r.Shares[0].Gross, r.Shares[1].Gross, r.Shares[2].Gross}
	want := []Centavos{3334, 3333, 3333}
	for i := range want {
		eq(t, "share", got[i], want[i])
	}
}

func TestWrongWays(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Senior}},
		Lines:  []Line{{Description: "Meal", Qty: 1, UnitPrice: peso(t, "112")}},
	}, DefaultParams())
	if len(r.WrongWays) != 3 {
		t.Fatalf("want 3 wrong ways, got %d", len(r.WrongWays))
	}
	eq(t, "VAT left in", r.WrongWays[0].Due, 8960)
	eq(t, "VAT left in, overcharge", r.WrongWays[0].Difference, 960)
	eq(t, "12% of menu", r.WrongWays[1].Due, 7885)
	eq(t, "12% of menu, undercharge", r.WrongWays[1].Difference, -115)
	eq(t, "discount forgotten", r.WrongWays[2].Due, 10000)
}

func TestStepsExplainTheOrder(t *testing.T) {
	r := mustCompute(t, Bill{
		Diners: []Diner{{Kind: Senior, Name: "Lola Nena"}, {Kind: Regular}},
		Lines:  []Line{{Description: "Meal", Qty: 2, UnitPrice: peso(t, "112")}},
	}, DefaultParams())
	all := strings.Join(r.Steps, "\n")
	for _, want := range []string{"split equally over 2", "Lola Nena", "less VAT ₱12.00 (VAT-exempt) = ₱100.00", "less 20% discount ₱20.00", "Amount due ₱192.00"} {
		if !strings.Contains(all, want) {
			t.Errorf("steps lack %q:\n%s", want, all)
		}
	}
}

func TestComputeRefusesBadInput(t *testing.T) {
	ok := Line{Description: "x", Qty: 1, UnitPrice: 100}
	cases := map[string]Bill{
		"no diners":        {Lines: []Line{ok}},
		"no lines":         {Diners: []Diner{{Kind: Regular}}},
		"bad kind":         {Diners: []Diner{{Kind: "vip"}}, Lines: []Line{ok}},
		"zero qty":         {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Description: "x", Qty: 0, UnitPrice: 1}}},
		"negative price":   {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Description: "x", Qty: 1, UnitPrice: -1}}},
		"no description":   {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Qty: 1, UnitPrice: 1}}},
		"diner off table":  {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Description: "x", Qty: 1, UnitPrice: 1, Diner: 2}}},
		"bill over limit":  {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Description: "x", Qty: 2, UnitPrice: MaxAmount}}},
		"too many diners":  {Diners: make([]Diner, MaxDiners+1), Lines: []Line{ok}},
		"negative diner #": {Diners: []Diner{{Kind: Regular}}, Lines: []Line{{Description: "x", Qty: 1, UnitPrice: 1, Diner: -1}}},
	}
	for name, b := range cases {
		if _, err := Compute(b, DefaultParams()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := DefaultParams()
	p.VATRate = 10001
	if _, err := Compute(Bill{Diners: []Diner{{Kind: Regular}}, Lines: []Line{ok}}, p); err == nil {
		t.Error("a VAT rate over 100% was accepted")
	}
	p = DefaultParams()
	p.ServiceChargeBase = "gross"
	if err := p.Validate(); err == nil {
		t.Error("an unknown service charge base was accepted")
	}
}

// Random tables: the invariants hold and nobody is ever charged more than the
// menu price or less than nothing.
func TestRandomBillsInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	kinds := []DinerKind{Regular, Regular, Senior, PWD}
	for i := 0; i < 3000; i++ {
		n := 1 + rng.Intn(8)
		b := Bill{}
		for j := 0; j < n; j++ {
			b.Diners = append(b.Diners, Diner{Kind: kinds[rng.Intn(len(kinds))]})
		}
		for j := 0; j < 1+rng.Intn(10); j++ {
			b.Lines = append(b.Lines, Line{Description: "item", Qty: int64(1 + rng.Intn(4)),
				UnitPrice: Centavos(rng.Intn(150000)), Diner: rng.Intn(n + 1), NotForDiscount: rng.Intn(10) == 0})
		}
		p := DefaultParams()
		p.VATRegistered = rng.Intn(4) != 0
		p.ServiceChargeRate = BPS(rng.Intn(2) * 1000)
		r, err := Compute(b, p)
		if err != nil {
			t.Fatalf("bill %d: %v", i, err)
		}
		var pays Centavos
		for _, s := range r.Shares {
			if s.Kind.Discounted() {
				pays += s.Base - s.Discount
			}
		}
		want := r.RegularGross + pays + r.ServiceCharge + r.ServiceChargeVAT
		if r.AmountDue != want {
			t.Fatalf("bill %d: due %s, parts add to %s", i, r.AmountDue, want)
		}
		if r.AmountDue-r.ServiceCharge > r.Gross || r.AmountDue < 0 {
			t.Fatalf("bill %d: due %s against gross %s", i, r.AmountDue, r.Gross)
		}
	}
}
