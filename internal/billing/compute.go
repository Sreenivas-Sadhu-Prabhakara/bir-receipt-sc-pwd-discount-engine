package billing

import (
	"errors"
	"fmt"
	"strings"
)

// DinerKind is who is eating: a regular customer, a senior citizen or a
// person with disability.
type DinerKind string

const (
	Regular DinerKind = "regular"
	Senior  DinerKind = "senior"
	PWD     DinerKind = "pwd"
)

// Label is the word the bill uses.
func (k DinerKind) Label() string {
	switch k {
	case Senior:
		return "Senior citizen"
	case PWD:
		return "Person with disability"
	default:
		return "Regular"
	}
}

// Discounted reports whether the kind carries the statutory discount and VAT
// exemption.
func (k DinerKind) Discounted() bool { return k == Senior || k == PWD }

// Diner is one person at the table. A senior citizen or PWD diner carries the
// name and ID number the invoice must show; a regular diner needs neither.
type Diner struct {
	Kind DinerKind `json:"kind"`
	Name string    `json:"name"`
	IDNo string    `json:"idNo"`
}

// Line is one item on the bill. UnitPrice is the price on the menu: VAT
// included if the seller is VAT-registered.
type Line struct {
	Description string   `json:"description"`
	Qty         int64    `json:"qty"`
	UnitPrice   Centavos `json:"unitPrice"`
	// Diner is 0 for an item the whole table shares, or the 1-based number
	// of the diner who ordered it for themselves.
	Diner int `json:"diner"`
	// NotForDiscount marks an item that is not for the senior's or PWD's own
	// consumption — a take-home box for someone else, say — so it is charged
	// in full even when that diner ordered it.
	NotForDiscount bool `json:"notForDiscount"`
}

// Bill is what the table ordered and who sat at it.
type Bill struct {
	Diners []Diner `json:"diners"`
	Lines  []Line  `json:"lines"`
}

// Service charge bases.
const (
	SCBaseBeforeDiscount = "net-before-discount"
	SCBaseAfterDiscount  = "net-after-discount"
)

// Params are the rates the computation runs on. Every one is editable in the
// tool, because rates and their treatment change and the owner's accountant
// has the last word.
type Params struct {
	VATRegistered bool `json:"vatRegistered"`
	VATRate       BPS  `json:"vatRate"`
	// DiscountRate is the senior citizen / PWD discount.
	DiscountRate BPS `json:"discountRate"`
	// ServiceChargeRate is 0 for an establishment that charges none.
	ServiceChargeRate BPS    `json:"serviceChargeRate"`
	ServiceChargeBase string `json:"serviceChargeBase"`
	// ServiceChargeVAT adds VAT on the service charge for a VAT-registered
	// seller. Off by default: check the treatment with your accountant.
	ServiceChargeVAT bool `json:"serviceChargeVat"`
}

// Rates the tool starts with. VAT 12% is the standard rate under the National
// Internal Revenue Code as amended by RA 9337; the 20% senior citizen / PWD
// discount is the figure in RA 9994 and RA 10754. Both are editable.
const (
	DefaultVATRate      BPS = 1200
	DefaultDiscountRate BPS = 2000
)

// DefaultParams is a VAT-registered restaurant with no service charge.
func DefaultParams() Params {
	return Params{
		VATRegistered:     true,
		VATRate:           DefaultVATRate,
		DiscountRate:      DefaultDiscountRate,
		ServiceChargeBase: SCBaseBeforeDiscount,
	}
}

// Validate refuses a rate outside 0–100% or an unknown service charge base.
func (p Params) Validate() error {
	for name, r := range map[string]BPS{"VAT rate": p.VATRate, "discount rate": p.DiscountRate, "service charge rate": p.ServiceChargeRate} {
		if r < 0 || r > MaxRate {
			return fmt.Errorf("the %s must be between 0%% and 100%%", name)
		}
	}
	if p.ServiceChargeBase != SCBaseBeforeDiscount && p.ServiceChargeBase != SCBaseAfterDiscount {
		return fmt.Errorf("service charge base %q is not %q or %q", p.ServiceChargeBase, SCBaseBeforeDiscount, SCBaseAfterDiscount)
	}
	return nil
}

// Limits on one bill.
const (
	MaxDiners = 100
	MaxLines  = 300
	MaxQty    = 10000
)

// LineAmount is a line with its extended amount.
type LineAmount struct {
	Line
	Amount Centavos `json:"amount"`
}

// Share is one diner's part of the bill.
type Share struct {
	Diner int       `json:"diner"`
	Kind  DinerKind `json:"kind"`
	Name  string    `json:"name"`
	IDNo  string    `json:"idNo"`
	// Gross is the diner's part at menu prices: their own items plus an
	// equal part of what the table shared.
	Gross Centavos `json:"gross"`
	// Base is what the discount is taken on: Gross net of VAT for a
	// VAT-registered seller, Gross itself for a non-VAT seller. Zero for a
	// regular diner.
	Base        Centavos `json:"base"`
	VATExempted Centavos `json:"vatExempted"`
	Discount    Centavos `json:"discount"`
}

// WrongWay is a common miscomputation of the same senior / PWD shares, shown
// beside the right answer so the difference is visible.
type WrongWay struct {
	Label      string   `json:"label"`
	Due        Centavos `json:"due"`
	Difference Centavos `json:"difference"` // wrong minus right: positive overcharges the customer
}

// Result is the whole computation, in the order the law takes it.
type Result struct {
	Params Params       `json:"params"`
	Lines  []LineAmount `json:"lines"`
	Shares []Share      `json:"shares"`

	Gross        Centavos `json:"gross"`        // every line at menu price
	RegularGross Centavos `json:"regularGross"` // the part charged in full

	VATableSales Centavos `json:"vatableSales"`
	VAT          Centavos `json:"vat"`
	NonVATSales  Centavos `json:"nonVatSales"` // a non-VAT seller's sales before discount

	DiscountedGross Centavos `json:"discountedGross"` // senior / PWD shares at menu price
	VATExemptSales  Centavos `json:"vatExemptSales"`  // those shares net of VAT, before the discount
	VATExempted     Centavos `json:"vatExempted"`     // the VAT taken off under the exemption
	SeniorDiscount  Centavos `json:"seniorDiscount"`
	PWDDiscount     Centavos `json:"pwdDiscount"`

	ServiceChargeBase Centavos `json:"serviceChargeBase"`
	ServiceCharge     Centavos `json:"serviceCharge"`
	ServiceChargeVAT  Centavos `json:"serviceChargeVat"`

	AmountDue Centavos `json:"amountDue"`

	Steps     []string   `json:"steps"`
	WrongWays []WrongWay `json:"wrongWays"`
}

// Compute works a bill through in the legally correct order:
//
//  1. Price every line, and give each diner their own items plus an equal
//     share of what the table shared.
//  2. A regular diner's share is charged at menu price; for a VAT-registered
//     seller it is split into VATable sales and VAT.
//  3. A senior's or PWD's share is first taken net of VAT — the sale to them
//     is VAT-exempt — and the discount is then taken on that VAT-exclusive
//     amount. For a non-VAT seller there is no VAT to remove and the discount
//     is taken on the menu price.
//  4. Service charge is added on the base the owner chose.
func Compute(bill Bill, p Params) (Result, error) {
	if err := p.Validate(); err != nil {
		return Result{}, err
	}
	if err := bill.validate(); err != nil {
		return Result{}, err
	}

	res := Result{Params: p, Lines: []LineAmount{}, Shares: []Share{}, Steps: []string{}, WrongWays: []WrongWay{}}
	n := len(bill.Diners)
	own := make([]Centavos, n)
	var shared, fullPrice Centavos

	for _, l := range bill.Lines {
		amount := Centavos(l.Qty) * l.UnitPrice
		res.Lines = append(res.Lines, LineAmount{Line: l, Amount: amount})
		res.Gross += amount
		switch {
		case l.NotForDiscount:
			fullPrice += amount
		case l.Diner == 0:
			shared += amount
		default:
			own[l.Diner-1] += amount
		}
	}

	parts := split(shared, n)
	regular := fullPrice
	discounted := 0
	for i, d := range bill.Diners {
		s := Share{Diner: i + 1, Kind: d.Kind, Name: strings.TrimSpace(d.Name), IDNo: strings.TrimSpace(d.IDNo), Gross: own[i] + parts[i]}
		if !d.Kind.Discounted() {
			regular += s.Gross
			res.Shares = append(res.Shares, s)
			continue
		}
		discounted++
		s.Base = s.Gross
		if p.VATRegistered {
			s.Base = NetOfVAT(s.Gross, p.VATRate)
			s.VATExempted = s.Gross - s.Base
		}
		s.Discount = Percent(s.Base, p.DiscountRate)
		res.Shares = append(res.Shares, s)

		res.DiscountedGross += s.Gross
		res.VATExempted += s.VATExempted
		if d.Kind == Senior {
			res.SeniorDiscount += s.Discount
		} else {
			res.PWDDiscount += s.Discount
		}
		if p.VATRegistered {
			res.VATExemptSales += s.Base
		} else {
			res.NonVATSales += s.Base
		}
		res.Steps = append(res.Steps, s.explain(p))
	}
	res.RegularGross = regular

	if p.VATRegistered {
		res.VATableSales = NetOfVAT(regular, p.VATRate)
		res.VAT = regular - res.VATableSales
		if regular > 0 {
			res.Steps = append([]string{fmt.Sprintf("Regular part ₱%s at menu price: VATable sales ₱%s + VAT %s ₱%s.",
				regular, res.VATableSales, p.VATRate, res.VAT)}, res.Steps...)
		}
	} else {
		res.NonVATSales += regular
		if regular > 0 {
			res.Steps = append([]string{fmt.Sprintf("Regular part ₱%s at menu price (non-VAT seller: no VAT to split out).", regular)}, res.Steps...)
		}
	}
	if shared > 0 {
		res.Steps = append([]string{fmt.Sprintf("Shared items ₱%s split equally over %d diners.", shared, n)}, res.Steps...)
	}

	discounts := res.SeniorDiscount + res.PWDDiscount
	res.ServiceChargeBase = res.VATableSales + res.VATExemptSales + res.NonVATSales
	if p.ServiceChargeBase == SCBaseAfterDiscount {
		res.ServiceChargeBase -= discounts
	}
	res.ServiceCharge = Percent(res.ServiceChargeBase, p.ServiceChargeRate)
	if p.VATRegistered && p.ServiceChargeVAT {
		res.ServiceChargeVAT = Percent(res.ServiceCharge, p.VATRate)
	}
	if res.ServiceCharge > 0 {
		res.Steps = append(res.Steps, fmt.Sprintf("Service charge %s of ₱%s (%s) = ₱%s.",
			p.ServiceChargeRate, res.ServiceChargeBase, scBaseLabel(p.ServiceChargeBase), res.ServiceCharge))
	}

	res.AmountDue = res.Gross - res.VATExempted - discounts + res.ServiceCharge + res.ServiceChargeVAT
	res.Steps = append(res.Steps, fmt.Sprintf("Amount due ₱%s.", res.AmountDue))

	if discounted > 0 && p.VATRegistered {
		res.WrongWays = wrongWays(res, p)
	}
	return res, res.check()
}

func scBaseLabel(base string) string {
	if base == SCBaseAfterDiscount {
		return "net of VAT, after the senior / PWD discount"
	}
	return "net of VAT, before the senior / PWD discount"
}

func (s Share) explain(p Params) string {
	who := fmt.Sprintf("Diner %d (%s", s.Diner, s.Kind.Label())
	if s.Name != "" {
		who += ", " + s.Name
	}
	who += ")"
	if p.VATRegistered {
		return fmt.Sprintf("%s: share ₱%s at menu price; less VAT ₱%s (VAT-exempt) = ₱%s; less %s discount ₱%s; pays ₱%s.",
			who, s.Gross, s.VATExempted, s.Base, p.DiscountRate, s.Discount, s.Base-s.Discount)
	}
	return fmt.Sprintf("%s: share ₱%s; less %s discount ₱%s; pays ₱%s.",
		who, s.Gross, p.DiscountRate, s.Discount, s.Base-s.Discount)
}

// wrongWays prices the discounted shares the ways owners commonly get them
// wrong, for comparison. Only the senior / PWD part differs between them.
func wrongWays(res Result, p Params) []WrongWay {
	var right, noExempt, vatOfMenu, noDiscount Centavos
	for _, s := range res.Shares {
		if !s.Kind.Discounted() {
			continue
		}
		right += s.Base - s.Discount
		// 20% off the menu price, VAT left in.
		noExempt += s.Gross - Percent(s.Gross, p.DiscountRate)
		// VAT taken as 12% of the menu price rather than 12/112 of it.
		less := s.Gross - Percent(s.Gross, p.VATRate)
		vatOfMenu += less - Percent(less, p.DiscountRate)
		// VAT removed, discount forgotten.
		noDiscount += s.Base
	}
	mk := func(label string, due Centavos) WrongWay {
		return WrongWay{Label: label, Due: due, Difference: due - right}
	}
	return []WrongWay{
		mk(fmt.Sprintf("%s off the menu price, VAT left in", p.DiscountRate), noExempt),
		mk(fmt.Sprintf("VAT taken as %s of the menu price instead of %s ÷ (100%% + %s)", p.VATRate, p.VATRate, p.VATRate), vatOfMenu),
		mk("VAT removed but the discount forgotten", noDiscount),
	}
}

// check asserts the invariants every result must satisfy. A failure here is
// a bug in this package, never a user error.
func (r Result) check() error {
	if r.Gross != r.RegularGross+r.DiscountedGross {
		return errors.New("internal: regular and discounted parts do not add up to the bill")
	}
	if r.Params.VATRegistered && r.Gross != r.VATableSales+r.VAT+r.VATExemptSales+r.VATExempted {
		return errors.New("internal: VAT split does not add back to the bill")
	}
	var sum Centavos
	for _, s := range r.Shares {
		sum += s.Gross
	}
	if sum+r.RegularGross-r.regularDinerGross() != r.Gross {
		return errors.New("internal: diner shares do not add up to the bill")
	}
	return nil
}

func (r Result) regularDinerGross() Centavos {
	var sum Centavos
	for _, s := range r.Shares {
		if !s.Kind.Discounted() {
			sum += s.Gross
		}
	}
	return sum
}

func (b Bill) validate() error {
	if len(b.Diners) == 0 {
		return errors.New("a bill needs at least one diner")
	}
	if len(b.Diners) > MaxDiners {
		return fmt.Errorf("a bill can have at most %d diners", MaxDiners)
	}
	if len(b.Lines) == 0 {
		return errors.New("the bill has no items")
	}
	if len(b.Lines) > MaxLines {
		return fmt.Errorf("a bill can have at most %d items", MaxLines)
	}
	for i, d := range b.Diners {
		switch d.Kind {
		case Regular, Senior, PWD:
		default:
			return fmt.Errorf("diner %d: %q is not regular, senior or pwd", i+1, d.Kind)
		}
	}
	var total Centavos
	for i, l := range b.Lines {
		at := fmt.Sprintf("item %d", i+1)
		if strings.TrimSpace(l.Description) == "" {
			return fmt.Errorf("%s has no description", at)
		}
		if l.Qty < 1 || l.Qty > MaxQty {
			return fmt.Errorf("%s: quantity must be 1 to %d", at, MaxQty)
		}
		if l.UnitPrice < 0 || l.UnitPrice > MaxAmount {
			return fmt.Errorf("%s: price must be ₱0 to ₱%s", at, MaxAmount)
		}
		if l.Diner < 0 || l.Diner > len(b.Diners) {
			return fmt.Errorf("%s is assigned to diner %d, but the table has %d", at, l.Diner, len(b.Diners))
		}
		total += Centavos(l.Qty) * l.UnitPrice
		if total > MaxAmount {
			return fmt.Errorf("the bill is over ₱%s, which this tool does not accept", MaxAmount)
		}
	}
	return nil
}
