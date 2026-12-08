package billing

import "testing"

func TestParsePeso(t *testing.T) {
	good := map[string]Centavos{
		"112": 11200, "112.5": 11250, "112.05": 11205, "1,234.50": 123450,
		"₱99": 9900, "PHP 10": 1000, " .5 ": 50, "0": 0, "10000000": MaxAmount,
	}
	for in, want := range good {
		got, err := ParsePeso(in)
		if err != nil || got != want {
			t.Errorf("ParsePeso(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "abc", "-5", "1.234", "1.", "12a", "10000000.01", "9999999999999"} {
		if _, err := ParsePeso(in); err == nil {
			t.Errorf("ParsePeso(%q) accepted", in)
		}
	}
}

func TestCentavosFormat(t *testing.T) {
	cases := map[Centavos]string{0: "0.00", 5: "0.05", 123456: "1,234.56", 100000000: "1,000,000.00", -150: "-1.50"}
	for in, want := range cases {
		if got := in.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", in, got, want)
		}
	}
	if got := Centavos(123456).Plain(); got != "1234.56" {
		t.Errorf("Plain = %q", got)
	}
}

func TestRates(t *testing.T) {
	good := map[string]BPS{"12": 1200, "12%": 1200, "10.5": 1050, "0": 0, "100": 10000, "0.25": 25}
	for in, want := range good {
		got, err := ParseRate(in)
		if err != nil || got != want {
			t.Errorf("ParseRate(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-1", "100.01", "abc", "12.345", "1."} {
		if _, err := ParseRate(in); err == nil {
			t.Errorf("ParseRate(%q) accepted", in)
		}
	}
	for in, want := range map[BPS]string{1200: "12%", 1050: "10.5%", 25: "0.25%", 0: "0%"} {
		if got := in.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", in, got, want)
		}
	}
}

func TestNetOfVATAndPercent(t *testing.T) {
	if got := NetOfVAT(11200, 1200); got != 10000 {
		t.Errorf("NetOfVAT(112.00) = %s", got)
	}
	if got := NetOfVAT(100, 1200); got != 89 { // 0.892857 -> 0.89
		t.Errorf("NetOfVAT(1.00) = %s", got)
	}
	if got := Percent(8929, 2000); got != 1786 { // 17.858 -> 17.86
		t.Errorf("Percent = %s", got)
	}
	if got := Percent(5, 1000); got != 1 { // 0.5 rounds half up
		t.Errorf("half-up: got %s", got)
	}
	parts := split(1001, 4)
	var sum Centavos
	for _, p := range parts {
		sum += p
	}
	if sum != 1001 || parts[0] != 251 || parts[3] != 250 {
		t.Errorf("split = %v", parts)
	}
}
