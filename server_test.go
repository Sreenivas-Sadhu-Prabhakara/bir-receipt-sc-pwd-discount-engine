package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/bir-receipt-sc-pwd-discount-engine/internal/billing"
)

var fixedNow = time.Date(2026, 12, 1, 12, 30, 0, 0, time.FixedZone("PHT", 8*3600))

func newTestServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "book.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	return NewServer(store, ui, func() time.Time { return fixedNow }), store
}

func do(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(method, target, reader))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return out
}

func configure(t *testing.T, srv *Server) {
	t.Helper()
	rec := do(t, srv, http.MethodPut, "/api/settings", map[string]any{
		"seller": billing.Seller{RegisteredName: "Dela Cruz Eatery", TIN: "123456789000", Address: "QC"},
		"series": billing.Series{Prefix: "SI-", First: 1, Last: 60},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("settings = %d: %s", rec.Code, rec.Body)
	}
}

var seniorBill = billing.Bill{
	Diners: []billing.Diner{{Kind: billing.Senior, Name: "Lola Nena", IDNo: "OSCA-1"}, {Kind: billing.Regular}},
	Lines:  []billing.Line{{Description: "Meal", Qty: 2, UnitPrice: 11200}},
}

func TestServesInterfaceWithHeaders(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<!DOCTYPE html>") {
		t.Fatalf("GET / = %d %q", rec.Code, rec.Body)
	}
	for _, h := range []string{"X-Content-Type-Options", "Referrer-Policy", "Cache-Control"} {
		if rec.Header().Get(h) == "" {
			t.Errorf("%s not set", h)
		}
	}
}

func TestComputeUsesSavedRates(t *testing.T) {
	srv, _ := newTestServer(t)
	res := decode[billing.Result](t, do(t, srv, http.MethodPost, "/api/compute", seniorBill))
	if res.AmountDue != 19200 {
		t.Fatalf("due = %s", res.AmountDue)
	}
	p := billing.DefaultParams()
	p.ServiceChargeRate = 1000
	if rec := do(t, srv, http.MethodPut, "/api/settings", map[string]any{"params": p}); rec.Code != http.StatusOK {
		t.Fatalf("params = %d %s", rec.Code, rec.Body)
	}
	res = decode[billing.Result](t, do(t, srv, http.MethodPost, "/api/compute", seniorBill))
	if res.ServiceCharge != 2000 { // 10% of (100.00 VATable + 100.00 VAT-exempt)
		t.Fatalf("service charge = %s", res.ServiceCharge)
	}
	if rec := do(t, srv, http.MethodPost, "/api/compute", map[string]any{"diners": []any{}}); rec.Code != http.StatusBadRequest {
		t.Errorf("empty bill = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodPost, "/api/compute", map[string]any{"surprise": 1}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field = %d", rec.Code)
	}
}

func TestIssueVoidAndSalesBook(t *testing.T) {
	srv, store := newTestServer(t)
	if rec := do(t, srv, http.MethodPost, "/api/invoice", map[string]any{"bill": seniorBill}); rec.Code != http.StatusBadRequest {
		t.Fatalf("issued before settings: %d", rec.Code)
	}
	configure(t, srv)

	inv := decode[billing.Invoice](t, do(t, srv, http.MethodPost, "/api/invoice", map[string]any{"bill": seniorBill}))
	if inv.Serial != "SI-01" || inv.Day != "2026-12-01" || inv.Result.AmountDue != 19200 {
		t.Fatalf("invoice = %s %s %s", inv.Serial, inv.Day, inv.Result.AmountDue)
	}
	second := decode[billing.Invoice](t, do(t, srv, http.MethodPost, "/api/invoice", map[string]any{"bill": seniorBill}))
	if second.Serial != "SI-02" {
		t.Fatalf("second = %s", second.Serial)
	}
	if rec := do(t, srv, http.MethodPost, "/api/void", voidRequest{Serial: "SI-02", Reason: "duplicate"}); rec.Code != http.StatusOK {
		t.Fatalf("void = %d %s", rec.Code, rec.Body)
	}

	// The data file on disk holds both, and reopening it gives the same book.
	reopened, err := OpenStore(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	reopened.Read(func(b *billing.Book) {
		if len(b.Invoices) != 2 || !b.Invoices[1].Void || b.Series.Next != 3 {
			t.Errorf("reopened book: %d invoices, next %d", len(b.Invoices), b.Series.Next)
		}
	})
	if info, err := os.Stat(store.Path()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode = %v, %v", info.Mode().Perm(), err)
	}

	list := decode[struct {
		Invoices []invoiceSummary `json:"invoices"`
	}](t, do(t, srv, http.MethodGet, "/api/invoices", nil))
	if len(list.Invoices) != 2 || list.Invoices[0].Serial != "SI-02" || list.Invoices[1].Discounted != 1 {
		t.Errorf("list = %+v", list.Invoices)
	}
	if rec := do(t, srv, http.MethodGet, "/api/invoice?serial=SI-01", nil); rec.Code != http.StatusOK {
		t.Errorf("get invoice = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/invoice?serial=nope", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing invoice = %d", rec.Code)
	}

	book := decode[salesBookResponse](t, do(t, srv, http.MethodGet, "/api/salesbook", nil))
	if book.Total.Issued != 2 || book.Total.Voided != 1 || book.Total.AmountDue != 19200 {
		t.Errorf("sales book total = %+v", book.Total)
	}
	csv := do(t, srv, http.MethodGet, "/api/salesbook.csv?from=2026-12-01&to=2026-12-31", nil)
	if !strings.HasPrefix(csv.Body.String(), "Day,First serial") || csv.Header().Get("Content-Disposition") == "" {
		t.Errorf("sales book CSV = %q", csv.Body)
	}
	if rec := do(t, srv, http.MethodGet, "/api/salesbook?from=2026-12-05&to=2026-12-01", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("backwards period = %d", rec.Code)
	}
	reg := do(t, srv, http.MethodGet, "/api/invoices.csv", nil)
	if strings.Count(reg.Body.String(), "\n") != 3 || !strings.Contains(reg.Body.String(), "void,duplicate") {
		t.Errorf("invoice CSV = %q", reg.Body)
	}

	state := decode[stateResponse](t, do(t, srv, http.MethodGet, "/api/state", nil))
	if state.Series.NextSerial != "SI-03" || state.Series.Remaining != 58 || state.Invoices != 2 || state.Seller.TIN != "123-456-789-000" {
		t.Errorf("state = %+v", state)
	}
}

func TestRejectedWritesChangeNothing(t *testing.T) {
	srv, store := newTestServer(t)
	configure(t, srv)
	bad := billing.Bill{Diners: []billing.Diner{{Kind: billing.Senior}}, Lines: seniorBill.Lines}
	if rec := do(t, srv, http.MethodPost, "/api/invoice", map[string]any{"bill": bad}); rec.Code != http.StatusBadRequest {
		t.Fatalf("senior without ID = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodPut, "/api/settings", map[string]any{
		"seller": billing.Seller{RegisteredName: "Changed", TIN: "123456789"},
		"params": billing.Params{VATRate: 99999, ServiceChargeBase: billing.SCBaseBeforeDiscount},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad params = %d", rec.Code)
	}
	store.Read(func(b *billing.Book) {
		if b.Series.Next != 1 || b.Seller.RegisteredName != "Dela Cruz Eatery" {
			t.Errorf("a rejected write leaked: next %d, seller %q", b.Series.Next, b.Seller.RegisteredName)
		}
	})
}

func TestStoreKeepsMemoryWhenSaveFails(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "sub", "book.json"))
	if err != nil {
		t.Fatal(err)
	}
	// A file where the directory should be makes every save fail.
	if err := os.WriteFile(filepath.Join(dir, "sub"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = store.Write(func(b *billing.Book) error {
		return b.SetSeller(billing.Seller{RegisteredName: "X", TIN: "123456789"})
	})
	if err == nil {
		t.Fatal("save into a file path succeeded")
	}
	store.Read(func(b *billing.Book) {
		if b.Seller.RegisteredName != "" {
			t.Error("memory changed although the save failed")
		}
	})
}

func TestOpenStoreRefusesCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Fatal("opened a corrupt data file")
	}
}
