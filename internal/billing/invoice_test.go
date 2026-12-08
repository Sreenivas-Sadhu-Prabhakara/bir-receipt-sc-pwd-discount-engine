package billing

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

var manila = time.FixedZone("PHT", 8*3600)

func at(day string, hour int) time.Time {
	d, _ := time.ParseInLocation(DayLayout, day, manila)
	return d.Add(time.Duration(hour) * time.Hour)
}

func readyBook(t *testing.T) *Book {
	t.Helper()
	b := New()
	if err := b.SetSeller(Seller{RegisteredName: "Dela Cruz Eatery", TIN: "123 456 789 00000", Address: "Quezon City"}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetSeries(Series{Prefix: "SI-", First: 1, Last: 500}); err != nil {
		t.Fatal(err)
	}
	return b
}

func meal(kind DinerKind, name, id string) Bill {
	return Bill{
		Diners: []Diner{{Kind: kind, Name: name, IDNo: id}},
		Lines:  []Line{{Description: "Meal", Qty: 1, UnitPrice: 11200}},
	}
}

func TestNormaliseTIN(t *testing.T) {
	for in, want := range map[string]string{
		"123456789": "123-456-789", "123-456-789-000": "123-456-789-000", "123 456 789 00000": "123-456-789-00000",
	} {
		got, err := NormaliseTIN(in)
		if err != nil || got != want {
			t.Errorf("NormaliseTIN(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"12345678", "1234567890", "12345678a", "123-456-789-0000"} {
		if _, err := NormaliseTIN(in); err == nil {
			t.Errorf("NormaliseTIN(%q) accepted", in)
		}
	}
}

func TestIssueNeedsSellerAndSeries(t *testing.T) {
	b := New()
	if _, err := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 12)); err == nil {
		t.Fatal("issued without a seller")
	}
	_ = b.SetSeller(Seller{RegisteredName: "X", TIN: "123456789"})
	if _, err := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 12)); err == nil {
		t.Fatal("issued without a serial range")
	}
	if len(b.Invoices) != 0 {
		t.Fatal("a refused invoice was recorded")
	}
}

func TestIssueIsSequentialAndVoidKeepsNumber(t *testing.T) {
	b := readyBook(t)
	first, err := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 12))
	if err != nil {
		t.Fatal(err)
	}
	if first.Serial != "SI-001" || first.Day != "2026-12-01" {
		t.Fatalf("first = %s on %s", first.Serial, first.Day)
	}
	if first.Seller.TIN != "123-456-789-00000" {
		t.Errorf("seller snapshot TIN = %q", first.Seller.TIN)
	}
	second, _ := b.Issue(meal(Senior, "Lola Nena", "OSCA-1"), Buyer{}, at("2026-12-01", 13))
	if second.Serial != "SI-002" || second.Result.AmountDue != 8000 {
		t.Fatalf("second = %s due %s", second.Serial, second.Result.AmountDue)
	}
	if _, err := b.Void("SI-001", "", at("2026-12-01", 14)); err == nil {
		t.Error("voided without a reason")
	}
	v, err := b.Void("SI-001", "wrong table", at("2026-12-01", 14))
	if err != nil || !v.Void {
		t.Fatalf("void: %v", err)
	}
	if _, err := b.Void("SI-001", "again", at("2026-12-01", 14)); err == nil {
		t.Error("voided twice")
	}
	if _, err := b.Void("SI-999", "x", at("2026-12-01", 14)); err == nil {
		t.Error("voided a number never issued")
	}
	third, _ := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 15))
	if third.Serial != "SI-003" {
		t.Errorf("a void freed its number: next = %s", third.Serial)
	}
	if b.Series.Remaining() != 497 {
		t.Errorf("remaining = %d", b.Series.Remaining())
	}
}

func TestSeniorOrPWDNeedsNameAndID(t *testing.T) {
	b := readyBook(t)
	if _, err := b.Issue(meal(Senior, "Lola Nena", ""), Buyer{}, at("2026-12-01", 12)); err == nil {
		t.Error("issued a senior discount with no ID number")
	}
	if _, err := b.Issue(meal(PWD, "", "PWD-1"), Buyer{}, at("2026-12-01", 12)); err == nil {
		t.Error("issued a PWD discount with no name")
	}
	if b.Series.Next != 1 {
		t.Error("a refused invoice used up a number")
	}
	if _, err := b.Issue(meal(Regular, "", ""), Buyer{TIN: "12"}, at("2026-12-01", 12)); err == nil {
		t.Error("accepted a malformed buyer TIN")
	}
}

func TestRangeRunsOutAndCannotOverlap(t *testing.T) {
	b := readyBook(t)
	if err := b.SetSeries(Series{Prefix: "A", First: 1, Last: 2}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 12)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Issue(meal(Regular, "", ""), Buyer{}, at("2026-12-01", 12)); err == nil {
		t.Fatal("issued past the end of the range")
	}
	if err := b.SetSeries(Series{Prefix: "A", First: 2, Last: 50}); err == nil {
		t.Error("a new range was allowed to reissue A2")
	}
	if err := b.SetSeries(Series{Prefix: "A", First: 3, Last: 50}); err != nil {
		t.Errorf("a following range was refused: %v", err)
	}
	if err := b.SetSeries(Series{Prefix: "B", First: 1, Last: 50}); err != nil {
		t.Errorf("a new prefix was refused: %v", err)
	}
	for _, bad := range []Series{{First: 0, Last: 5}, {First: 5, Last: 4}, {First: 1, Last: 5, Next: 9}, {Prefix: strings.Repeat("x", 13), First: 1, Last: 2}} {
		if err := b.SetSeries(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if got := (Series{Prefix: "OR", First: 1, Last: 10000}).Format(42); got != "OR00042" {
		t.Errorf("Format = %q", got)
	}
}

func TestSalesBook(t *testing.T) {
	b := readyBook(t)
	issue := func(bill Bill, day string, hour int) Invoice {
		inv, err := b.Issue(bill, Buyer{}, at(day, hour))
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	issue(meal(Regular, "", ""), "2026-12-01", 11)
	issue(meal(Senior, "Lola Nena", "OSCA-1"), "2026-12-01", 12)
	issue(meal(PWD, "Juan", "PWD-9"), "2026-12-01", 13)
	issue(meal(Regular, "", ""), "2026-12-02", 11)
	issue(meal(Regular, "", ""), "2026-12-02", 12)
	if _, err := b.Void("SI-005", "customer walked out", at("2026-12-02", 13)); err != nil {
		t.Fatal(err)
	}
	issue(meal(Regular, "", ""), "2026-12-05", 9)

	rows, total, err := b.SalesBook("2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	d1 := rows[0]
	if d1.FirstSerial != "SI-001" || d1.LastSerial != "SI-003" || d1.Issued != 3 {
		t.Errorf("day 1 = %+v", d1)
	}
	eq(t, "day 1 VATable", d1.VATableSales, 10000)
	eq(t, "day 1 VAT", d1.VAT, 1200)
	eq(t, "day 1 VAT-exempt", d1.VATExemptSales, 20000)
	eq(t, "day 1 senior", d1.SeniorDiscount, 2000)
	eq(t, "day 1 PWD", d1.PWDDiscount, 2000)
	eq(t, "day 1 due", d1.AmountDue, 11200+8000+8000)
	d2 := rows[1]
	if d2.Issued != 2 || d2.Voided != 1 || d2.LastSerial != "SI-005" {
		t.Errorf("day 2 = %+v", d2)
	}
	eq(t, "day 2 due (void excluded)", d2.AmountDue, 11200)
	if total.Issued != 5 || total.FirstSerial != "SI-001" || total.LastSerial != "SI-005" {
		t.Errorf("total = %+v", total)
	}
	eq(t, "total due", total.AmountDue, 27200+11200)

	var out bytes.Buffer
	if err := WriteSalesBookCSV(&out, rows, total); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[3], "Total,SI-001,SI-005,5,1,") || !strings.HasSuffix(lines[3], ",384.00") {
		t.Errorf("CSV:\n%s", out.String())
	}

	if _, _, err := b.SalesBook("2026-12-02", "2026-12-01"); err == nil {
		t.Error("accepted a backwards period")
	}
	if _, _, err := b.SalesBook("yesterday", "2026-12-01"); err == nil {
		t.Error("accepted a non-date")
	}
}

func TestInvoicesCSVGuardsFormulas(t *testing.T) {
	b := readyBook(t)
	if _, err := b.Issue(meal(Regular, "", ""), Buyer{Name: "=HYPERLINK(\"x\")"}, at("2026-12-01", 12)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteInvoicesCSV(&out, b.Invoices); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"'=HYPERLINK(""x"")"`) {
		t.Errorf("formula not neutralised:\n%s", out.String())
	}
}
