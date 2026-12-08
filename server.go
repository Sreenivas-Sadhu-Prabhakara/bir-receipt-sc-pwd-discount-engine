package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/bir-receipt-sc-pwd-discount-engine/internal/billing"
)

// maxBodyBytes caps every request body. A bill of a few hundred lines is far
// inside it.
const maxBodyBytes = 1 << 20 // 1 MiB

// LowSerialWarning is how many numbers left in the registered range trigger a
// warning to get the next range registered.
const LowSerialWarning = 50

// Server wires the local web interface and the JSON API over one Store. The
// interface is served from the binary and talks to /api on the same loopback
// address; there is no other origin and no outbound request.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock invoices are stamped with.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("POST /api/compute", s.handleCompute)
	s.mux.HandleFunc("POST /api/invoice", s.handleIssue)
	s.mux.HandleFunc("POST /api/void", s.handleVoid)
	s.mux.HandleFunc("GET /api/invoices", s.handleInvoices)
	s.mux.HandleFunc("GET /api/invoice", s.handleInvoice)
	s.mux.HandleFunc("GET /api/invoices.csv", s.handleInvoicesCSV)
	s.mux.HandleFunc("GET /api/salesbook", s.handleSalesBook)
	s.mux.HandleFunc("GET /api/salesbook.csv", s.handleSalesBookCSV)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
}

// ---------- reads ----------

type seriesInfo struct {
	billing.Series
	Configured bool   `json:"configured"`
	Remaining  int64  `json:"remaining"`
	NextSerial string `json:"nextSerial"`
	Low        bool   `json:"low"`
}

type stateResponse struct {
	Today    string         `json:"today"`
	DataFile string         `json:"dataFile"`
	Seller   billing.Seller `json:"seller"`
	Params   billing.Params `json:"params"`
	Series   seriesInfo     `json:"series"`
	Invoices int            `json:"invoices"`
	Defaults billing.Params `json:"defaults"`
	Limits   map[string]int `json:"limits"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:    s.now().Format(billing.DayLayout),
		DataFile: s.store.Path(),
		Defaults: billing.DefaultParams(),
		Limits:   map[string]int{"diners": billing.MaxDiners, "lines": billing.MaxLines, "qty": billing.MaxQty},
	}
	s.store.Read(func(b *billing.Book) {
		out.Seller = b.Seller
		out.Params = b.Params
		out.Invoices = len(b.Invoices)
		out.Series = seriesInfo{Series: b.Series, Configured: b.Series.Configured(), Remaining: b.Series.Remaining()}
		if out.Series.Remaining > 0 {
			out.Series.NextSerial = b.Series.Format(b.Series.Next)
		}
		out.Series.Low = out.Series.Configured && out.Series.Remaining <= LowSerialWarning
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCompute(w http.ResponseWriter, r *http.Request) {
	var bill billing.Bill
	if err := decodeBody(r, &bill); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var p billing.Params
	s.store.Read(func(b *billing.Book) { p = b.Params })
	res, err := billing.Compute(bill, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// invoiceSummary is one row of the invoice list.
type invoiceSummary struct {
	Serial     string           `json:"serial"`
	IssuedAt   string           `json:"issuedAt"`
	Day        string           `json:"day"`
	Void       bool             `json:"void"`
	VoidReason string           `json:"voidReason,omitempty"`
	Buyer      string           `json:"buyer"`
	Diners     int              `json:"diners"`
	Discounted int              `json:"discounted"`
	AmountDue  billing.Centavos `json:"amountDue"`
}

func (s *Server) handleInvoices(w http.ResponseWriter, r *http.Request) {
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	if day == "" {
		day = s.now().Format(billing.DayLayout)
	}
	if _, err := time.Parse(billing.DayLayout, day); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a date (YYYY-MM-DD)", day))
		return
	}
	out := []invoiceSummary{}
	s.store.Read(func(b *billing.Book) {
		for i := len(b.Invoices) - 1; i >= 0; i-- {
			inv := b.Invoices[i]
			if inv.Day != day {
				continue
			}
			row := invoiceSummary{Serial: inv.Serial, IssuedAt: inv.IssuedAt, Day: inv.Day, Void: inv.Void,
				VoidReason: inv.VoidReason, Buyer: inv.Buyer.Name, Diners: len(inv.Bill.Diners), AmountDue: inv.Result.AmountDue}
			for _, d := range inv.Bill.Diners {
				if d.Kind.Discounted() {
					row.Discounted++
				}
			}
			out = append(out, row)
		}
	})
	writeJSON(w, http.StatusOK, map[string]any{"day": day, "invoices": out})
}

func (s *Server) handleInvoice(w http.ResponseWriter, r *http.Request) {
	serial := r.URL.Query().Get("serial")
	var inv billing.Invoice
	var ok bool
	s.store.Read(func(b *billing.Book) { inv, ok = b.Find(serial) })
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("no invoice %q in the book", serial))
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (s *Server) handleInvoicesCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="invoice-register.csv"`)
	// An export does not touch the data file; a write that fails part-way
	// can only stop, and the owner downloads it again.
	s.store.Read(func(b *billing.Book) { _ = billing.WriteInvoicesCSV(w, b.Invoices) })
}

type salesBookResponse struct {
	From  string           `json:"from"`
	To    string           `json:"to"`
	Rows  []billing.DayRow `json:"rows"`
	Total billing.DayRow   `json:"total"`
}

func (s *Server) salesBook(r *http.Request) (salesBookResponse, error) {
	today := s.now().Format(billing.DayLayout)
	q := r.URL.Query()
	out := salesBookResponse{From: strings.TrimSpace(q.Get("from")), To: strings.TrimSpace(q.Get("to"))}
	if out.From == "" {
		out.From = today
	}
	if out.To == "" {
		out.To = out.From
	}
	var err error
	s.store.Read(func(b *billing.Book) { out.Rows, out.Total, err = b.SalesBook(out.From, out.To) })
	return out, err
}

func (s *Server) handleSalesBook(w http.ResponseWriter, r *http.Request) {
	out, err := s.salesBook(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSalesBookCSV(w http.ResponseWriter, r *http.Request) {
	out, err := s.salesBook(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sales-book-%s-to-%s.csv"`, out.From, out.To))
	_ = billing.WriteSalesBookCSV(w, out.Rows, out.Total)
}

// ---------- writes ----------

type issueRequest struct {
	Bill  billing.Bill  `json:"bill"`
	Buyer billing.Buyer `json:"buyer"`
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	var in issueRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var inv billing.Invoice
	if err := s.store.Write(func(b *billing.Book) error {
		var err error
		inv, err = b.Issue(in.Bill, in.Buyer, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

type voidRequest struct {
	Serial string `json:"serial"`
	Reason string `json:"reason"`
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	var in voidRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var inv billing.Invoice
	if err := s.store.Write(func(b *billing.Book) error {
		var err error
		inv, err = b.Void(in.Serial, in.Reason, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

type settingsRequest struct {
	Seller *billing.Seller `json:"seller"`
	Params *billing.Params `json:"params"`
	Series *billing.Series `json:"series"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *billing.Book) error {
		if in.Seller != nil {
			if err := b.SetSeller(*in.Seller); err != nil {
				return err
			}
		}
		if in.Params != nil {
			if err := b.SetParams(*in.Params); err != nil {
				return err
			}
		}
		if in.Series != nil {
			if err := b.SetSeries(*in.Series); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
