package billing

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Seller is the business as it is registered with the BIR. Every invoice
// carries a copy taken when it was issued, so a later change of address does
// not rewrite invoices already given out.
type Seller struct {
	RegisteredName string `json:"registeredName"`
	TradeName      string `json:"tradeName"`
	TIN            string `json:"tin"`
	Address        string `json:"address"`
}

// Series is the run of serial numbers the business is registered to use,
// such as one printed booklet or one registered POS range. Next is the number
// the next invoice will carry.
type Series struct {
	Prefix string `json:"prefix"`
	First  int64  `json:"first"`
	Last   int64  `json:"last"`
	Next   int64  `json:"next"`
	// Authority is the owner's own note of the permit or registration that
	// covers this range; the tool does not interpret it.
	Authority string `json:"authority"`
}

// Configured reports whether a range has been entered at all.
func (s Series) Configured() bool { return s.First > 0 && s.Last >= s.First }

// Remaining is how many numbers are left in the range.
func (s Series) Remaining() int64 {
	if !s.Configured() || s.Next > s.Last {
		return 0
	}
	return s.Last - s.Next + 1
}

// Format renders a number in this series: prefix, then zero-padded to the
// width of the last number, so the numbers sort as text.
func (s Series) Format(no int64) string {
	width := len(strconv.FormatInt(s.Last, 10))
	return fmt.Sprintf("%s%0*d", s.Prefix, width, no)
}

// MaxSerial bounds a serial number.
const MaxSerial = 9_999_999_999

// Buyer is the customer's details, where the invoice needs them.
type Buyer struct {
	Name    string `json:"name"`
	TIN     string `json:"tin"`
	Address string `json:"address"`
}

// Invoice is one issued invoice. Once issued its number is used for good: a
// mistake is voided, never deleted or renumbered.
type Invoice struct {
	Serial     string `json:"serial"`
	No         int64  `json:"no"`
	Prefix     string `json:"prefix"`
	IssuedAt   string `json:"issuedAt"`
	Day        string `json:"day"`
	Seller     Seller `json:"seller"`
	Buyer      Buyer  `json:"buyer"`
	Bill       Bill   `json:"bill"`
	Result     Result `json:"result"`
	Void       bool   `json:"void"`
	VoidReason string `json:"voidReason,omitempty"`
	VoidedAt   string `json:"voidedAt,omitempty"`
}

// Book is everything the tool keeps: the seller, the rates, the serial range
// and every invoice issued, voided ones included.
type Book struct {
	Seller   Seller    `json:"seller"`
	Params   Params    `json:"params"`
	Series   Series    `json:"series"`
	Invoices []Invoice `json:"invoices"`
}

// New is an empty book with the default rates.
func New() *Book {
	return &Book{Params: DefaultParams(), Invoices: []Invoice{}}
}

// Normalise fills what an older or hand-edited data file may lack.
func (b *Book) Normalise() {
	if b.Invoices == nil {
		b.Invoices = []Invoice{}
	}
	if b.Params.ServiceChargeBase == "" {
		b.Params.ServiceChargeBase = SCBaseBeforeDiscount
	}
}

// NormaliseTIN strips spaces and dashes and checks the digit count: 9 digits,
// or 9 plus a 3- or 5-digit branch code. It returns the TIN grouped in threes
// with the branch code last, e.g. "123-456-789-00000".
func NormaliseTIN(raw string) (string, error) {
	digits := strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(raw))
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("TIN %q: digits only", raw)
		}
	}
	switch len(digits) {
	case 9, 12, 14:
	default:
		return "", fmt.Errorf("TIN %q: expected 9 digits, or 9 plus a 3- or 5-digit branch code", raw)
	}
	out := digits[0:3] + "-" + digits[3:6] + "-" + digits[6:9]
	if len(digits) > 9 {
		out += "-" + digits[9:]
	}
	return out, nil
}

// SetSeller validates and stores the seller.
func (b *Book) SetSeller(s Seller) error {
	s.RegisteredName = strings.TrimSpace(s.RegisteredName)
	s.TradeName = strings.TrimSpace(s.TradeName)
	s.Address = strings.TrimSpace(s.Address)
	if s.TIN = strings.TrimSpace(s.TIN); s.TIN != "" {
		tin, err := NormaliseTIN(s.TIN)
		if err != nil {
			return err
		}
		s.TIN = tin
	}
	b.Seller = s
	return nil
}

// SetParams validates and stores the rates. They apply to invoices issued
// from now on; issued invoices keep the rates they were computed with.
func (b *Book) SetParams(p Params) error {
	if err := p.Validate(); err != nil {
		return err
	}
	b.Params = p
	return nil
}

// SetSeries starts a new serial range, or corrects the current one. A range
// may never reach back over a number already issued under the same prefix:
// that is how a duplicate invoice number would happen.
func (b *Book) SetSeries(s Series) error {
	s.Prefix = strings.TrimSpace(s.Prefix)
	s.Authority = strings.TrimSpace(s.Authority)
	if len(s.Prefix) > 12 {
		return errors.New("the serial prefix can be at most 12 characters")
	}
	if s.First < 1 || s.Last < s.First || s.Last > MaxSerial {
		return fmt.Errorf("the range must run from 1 or more up to at most %d, first to last", int64(MaxSerial))
	}
	if s.Next == 0 {
		s.Next = s.First
	}
	if s.Next < s.First || s.Next > s.Last+1 {
		return errors.New("the next number must be inside the range")
	}
	for _, inv := range b.Invoices {
		if inv.Prefix == s.Prefix && inv.No >= s.Next && inv.No <= s.Last {
			return fmt.Errorf("invoice %s has already been issued, and this range would issue that number again", inv.Serial)
		}
	}
	b.Series = s
	return nil
}

// Issue computes the bill, takes the next serial number and records the
// invoice. Nothing is recorded if any check fails.
func (b *Book) Issue(bill Bill, buyer Buyer, at time.Time) (Invoice, error) {
	if b.Seller.RegisteredName == "" || b.Seller.TIN == "" {
		return Invoice{}, errors.New("enter the seller's registered name and TIN under Settings before issuing an invoice")
	}
	if !b.Series.Configured() {
		return Invoice{}, errors.New("enter the serial number range you are registered to use under Settings before issuing an invoice")
	}
	if b.Series.Remaining() == 0 {
		return Invoice{}, fmt.Errorf("the range %s–%s is used up; enter your next registered range under Settings",
			b.Series.Format(b.Series.First), b.Series.Format(b.Series.Last))
	}
	for i, d := range bill.Diners {
		if d.Kind.Discounted() && (strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.IDNo) == "") {
			return Invoice{}, fmt.Errorf("diner %d is a %s: the invoice needs their name and ID number", i+1, strings.ToLower(d.Kind.Label()))
		}
	}
	buyer.Name = strings.TrimSpace(buyer.Name)
	buyer.Address = strings.TrimSpace(buyer.Address)
	if buyer.TIN = strings.TrimSpace(buyer.TIN); buyer.TIN != "" {
		tin, err := NormaliseTIN(buyer.TIN)
		if err != nil {
			return Invoice{}, fmt.Errorf("buyer's %w", err)
		}
		buyer.TIN = tin
	}

	res, err := Compute(bill, b.Params)
	if err != nil {
		return Invoice{}, err
	}
	no := b.Series.Next
	inv := Invoice{
		Serial:   b.Series.Format(no),
		No:       no,
		Prefix:   b.Series.Prefix,
		IssuedAt: at.Format(time.RFC3339),
		Day:      at.Format(DayLayout),
		Seller:   b.Seller,
		Buyer:    buyer,
		Bill:     bill,
		Result:   res,
	}
	b.Series.Next++
	b.Invoices = append(b.Invoices, inv)
	return inv, nil
}

// Void marks an issued invoice void. Its number stays used and it stays in
// the book; it simply stops counting towards sales.
func (b *Book) Void(serial, reason string, at time.Time) (Invoice, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Invoice{}, errors.New("give a reason for the void")
	}
	for i := range b.Invoices {
		inv := &b.Invoices[i]
		if inv.Serial != serial {
			continue
		}
		if inv.Void {
			return Invoice{}, fmt.Errorf("invoice %s is already void", serial)
		}
		inv.Void, inv.VoidReason, inv.VoidedAt = true, reason, at.Format(time.RFC3339)
		return *inv, nil
	}
	return Invoice{}, fmt.Errorf("no invoice %s in the book", serial)
}

// Find returns the invoice with that serial.
func (b *Book) Find(serial string) (Invoice, bool) {
	for _, inv := range b.Invoices {
		if inv.Serial == serial {
			return inv, true
		}
	}
	return Invoice{}, false
}
