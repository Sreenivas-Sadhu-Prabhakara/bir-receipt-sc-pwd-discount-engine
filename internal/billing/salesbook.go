package billing

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
)

// DayLayout is how a day is written everywhere in the tool.
const DayLayout = "2006-01-02"

// DayRow is one day of the sales book: the serial range issued that day and
// the day's totals, split the way an invoice splits them. Void invoices are
// counted and their numbers fall inside the range, but none of their money is
// in the totals.
type DayRow struct {
	Day         string `json:"day"`
	FirstSerial string `json:"firstSerial"`
	LastSerial  string `json:"lastSerial"`
	Issued      int    `json:"issued"`
	Voided      int    `json:"voided"`

	Gross            Centavos `json:"gross"`
	VATableSales     Centavos `json:"vatableSales"`
	VAT              Centavos `json:"vat"`
	NonVATSales      Centavos `json:"nonVatSales"`
	VATExemptSales   Centavos `json:"vatExemptSales"`
	VATExempted      Centavos `json:"vatExempted"`
	SeniorDiscount   Centavos `json:"seniorDiscount"`
	PWDDiscount      Centavos `json:"pwdDiscount"`
	ServiceCharge    Centavos `json:"serviceCharge"`
	ServiceChargeVAT Centavos `json:"serviceChargeVat"`
	AmountDue        Centavos `json:"amountDue"`
}

func (d *DayRow) add(inv Invoice) {
	if d.Issued == 0 {
		d.FirstSerial = inv.Serial
	}
	d.LastSerial = inv.Serial
	d.Issued++
	if inv.Void {
		d.Voided++
		return
	}
	r := inv.Result
	d.Gross += r.Gross
	d.VATableSales += r.VATableSales
	d.VAT += r.VAT
	d.NonVATSales += r.NonVATSales
	d.VATExemptSales += r.VATExemptSales
	d.VATExempted += r.VATExempted
	d.SeniorDiscount += r.SeniorDiscount
	d.PWDDiscount += r.PWDDiscount
	d.ServiceCharge += r.ServiceCharge
	d.ServiceChargeVAT += r.ServiceChargeVAT
	d.AmountDue += r.AmountDue
}

func (d *DayRow) merge(o DayRow) {
	if d.Issued == 0 {
		d.FirstSerial = o.FirstSerial
	}
	if o.Issued > 0 {
		d.LastSerial = o.LastSerial
	}
	d.Issued += o.Issued
	d.Voided += o.Voided
	d.Gross += o.Gross
	d.VATableSales += o.VATableSales
	d.VAT += o.VAT
	d.NonVATSales += o.NonVATSales
	d.VATExemptSales += o.VATExemptSales
	d.VATExempted += o.VATExempted
	d.SeniorDiscount += o.SeniorDiscount
	d.PWDDiscount += o.PWDDiscount
	d.ServiceCharge += o.ServiceCharge
	d.ServiceChargeVAT += o.ServiceChargeVAT
	d.AmountDue += o.AmountDue
}

// SalesBook summarises the invoices issued from one day to another,
// inclusive, one row per day that has any, oldest first, with a total row.
// Invoices are taken in the order they were issued, which is serial order.
func (b *Book) SalesBook(from, to string) ([]DayRow, DayRow, error) {
	f, err := time.Parse(DayLayout, from)
	if err != nil {
		return nil, DayRow{}, fmt.Errorf("%q is not a date (YYYY-MM-DD)", from)
	}
	t, err := time.Parse(DayLayout, to)
	if err != nil {
		return nil, DayRow{}, fmt.Errorf("%q is not a date (YYYY-MM-DD)", to)
	}
	if t.Before(f) {
		return nil, DayRow{}, fmt.Errorf("the period ends on %s, before it starts on %s", to, from)
	}
	rows := []DayRow{}
	index := map[string]int{}
	for _, inv := range b.Invoices {
		if inv.Day < from || inv.Day > to {
			continue
		}
		i, ok := index[inv.Day]
		if !ok {
			i = len(rows)
			index[inv.Day] = i
			rows = append(rows, DayRow{Day: inv.Day})
		}
		rows[i].add(inv)
	}
	// Issue order is day order unless the clock was changed; keep the
	// book in day order regardless.
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j].Day < rows[j-1].Day; j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
	total := DayRow{Day: "Total"}
	for _, r := range rows {
		total.merge(r)
	}
	return rows, total, nil
}

// SalesBookHeader is the CSV header, in the column order of the rows.
var SalesBookHeader = []string{
	"Day", "First serial", "Last serial", "Issued", "Voided",
	"Gross at menu price", "VATable sales", "VAT", "Non-VAT sales",
	"VAT-exempt sales (SC/PWD)", "VAT exempted (SC/PWD)", "Senior citizen discount", "PWD discount",
	"Service charge", "VAT on service charge", "Amount due",
}

func (d DayRow) record() []string {
	return []string{
		d.Day, d.FirstSerial, d.LastSerial, fmt.Sprint(d.Issued), fmt.Sprint(d.Voided),
		d.Gross.Plain(), d.VATableSales.Plain(), d.VAT.Plain(), d.NonVATSales.Plain(),
		d.VATExemptSales.Plain(), d.VATExempted.Plain(), d.SeniorDiscount.Plain(), d.PWDDiscount.Plain(),
		d.ServiceCharge.Plain(), d.ServiceChargeVAT.Plain(), d.AmountDue.Plain(),
	}
}

// WriteSalesBookCSV writes the rows and the total as CSV.
func WriteSalesBookCSV(w io.Writer, rows []DayRow, total DayRow) error {
	out := csv.NewWriter(w)
	if err := out.Write(SalesBookHeader); err != nil {
		return err
	}
	for _, r := range append(rows, total) {
		if err := out.Write(r.record()); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// InvoiceHeader is the CSV header of the invoice register export.
var InvoiceHeader = []string{
	"Serial", "Issued at", "Status", "Void reason", "Buyer", "Buyer TIN",
	"Senior / PWD diners", "Gross at menu price", "VATable sales", "VAT", "Non-VAT sales",
	"VAT-exempt sales (SC/PWD)", "Senior citizen discount", "PWD discount", "Service charge", "Amount due",
}

// cell keeps a typed name from being read as a formula when the CSV is
// opened in a spreadsheet.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteInvoicesCSV writes one row per invoice, void ones included, in issue
// order: the register an examiner would ask to see.
func WriteInvoicesCSV(w io.Writer, invoices []Invoice) error {
	out := csv.NewWriter(w)
	if err := out.Write(InvoiceHeader); err != nil {
		return err
	}
	for _, inv := range invoices {
		status := "issued"
		if inv.Void {
			status = "void"
		}
		ids := ""
		for _, d := range inv.Bill.Diners {
			if d.Kind.Discounted() {
				if ids != "" {
					ids += "; "
				}
				ids += fmt.Sprintf("%s %s (%s)", d.Kind, d.Name, d.IDNo)
			}
		}
		r := inv.Result
		if err := out.Write([]string{
			inv.Serial, inv.IssuedAt, status, cell(inv.VoidReason), cell(inv.Buyer.Name), inv.Buyer.TIN, cell(ids),
			r.Gross.Plain(), r.VATableSales.Plain(), r.VAT.Plain(), r.NonVATSales.Plain(),
			r.VATExemptSales.Plain(), r.SeniorDiscount.Plain(), r.PWDDiscount.Plain(), r.ServiceCharge.Plain(), r.AmountDue.Plain(),
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}
