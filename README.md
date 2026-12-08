# BIR Receipt & SC/PWD Discount Engine

A free, single-binary point-of-bill tool for food businesses in the Philippines. It computes VAT, the **senior citizen / PWD 20% discount with VAT exemption in the legally correct order** (VAT out of the discounted diner's share first, then 20% off the VAT-exclusive amount), splits a shared table fairly, adds the service charge, numbers each sales invoice sequentially from your registered range, and keeps a daily sales book.

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)** — open-source tools for micro and small businesses in India and the Philippines. Explainer: <https://sreenivas-sadhu-prabhakara.github.io/bir-receipt-sc-pwd-discount-engine/>

## What it does

```
Senior orders a ₱112.00 meal at a VAT-registered restaurant
  Menu price (VAT included)        ₱112.00
  Less VAT 112 − 112 ÷ 1.12        −₱12.00   VAT-exempt sale
  Less 20% of ₱100.00              −₱20.00
  Amount due                        ₱80.00
```

- **Bill computation** — diners (regular, senior citizen, PWD) and items, each shared by the table or assigned to one diner; items not for the senior's/PWD's own consumption can be marked and charged in full. Output: VATable sales, VAT, VAT-exempt sales, VAT exempted, senior and PWD discounts separately, service charge, amount due, and every step in words.
- **The wrong ways, side by side** — each bill also shows what the SC/PWD share would come to under the three common miscomputations (20% off the VAT-inclusive price; VAT as 12% of the menu price; discount forgotten), and by how much each over- or undercharges.
- **Sales invoice** with the seller's registered name, TIN and branch code, address, VAT status, serial number, date, buyer details, items, VAT breakdown, and each senior's/PWD's name, ID number and a signature line. Printable.
- **Sequential numbering** from the range you are registered to use: no gaps, no reuse, voids keep their number, a new range that would reissue a used number is refused, warning at ≤ 50 numbers left.
- **Daily sales book** — per day: serial range, issued, voided, VATable sales, VAT, VAT-exempt sales, non-VAT sales, senior discount, PWD discount, service charge, amount due; CSV download. Full invoice register CSV too.

All money is integer centavos; every rounding is half-up to the centavo, once, and the parts are checked to add back exactly.

## Who it's for

Cafes, carinderias, restaurants and caterers in the Philippines — the owner or cashier who has to get a senior's or PWD's bill right at the counter and keep the numbering and the day's totals straight for the BIR.

## The named rules it implements

| Rule | Instrument | In the tool |
| --- | --- | --- |
| 20% discount and VAT exemption on a senior citizen's food in restaurants, for their exclusive use | Expanded Senior Citizens Act of 2010 (RA 9994) | VAT removed from the senior's share, then 20% off the VAT-exclusive amount |
| 20% discount for persons with disability | Magna Carta for Disabled Persons (RA 7277), as amended by RA 9442 | PWD discount, tallied separately from senior |
| VAT exemption extended to PWD purchases | RA 10754 (2016) | PWD share computed VAT-out-first like a senior's |
| 12% VAT | National Internal Revenue Code, as amended by RA 9337 | Default VAT rate, editable |
| Sales invoice as the primary document; official receipt no longer the primary document | Ease of Paying Taxes Act (RA 11976) | The document issued is a "Sales Invoice" |

## Install and run

Go 1.25+, standard library only.

```sh
go build -o bir-receipt-sc-pwd-discount-engine .
./bir-receipt-sc-pwd-discount-engine                      # http://127.0.0.1:8080/
./bir-receipt-sc-pwd-discount-engine -addr 127.0.0.1:8137 -data ~/invoices.json

gofmt -l . && go vet ./... && go test ./...               # checks
```

Then under **Settings** enter the business's registered name, TIN and address, VAT status and your registered serial range. Data lives in one JSON file (`-data`, default `./bir-receipt-sc-pwd-discount-engine-data.json`), written atomically with owner-only permissions. The tool binds to loopback and makes no outbound network call.

Layout: `internal/billing/` is the pure domain (computation, invoice book, sales book) with its tests; `server.go`/`store.go` are the stdlib HTTP API and the JSON file; `web/` is the embedded interface; `docs/` is the Pages explainer.

## Scope and accuracy

- **Not a BIR-accredited POS or CAS.** Using it registers nothing. If invoices are issued from a machine, that system must itself be registered; otherwise the invoice of record is your registered booklet, and this tool is the computation and a register kept alongside it. No EIS (Electronic Invoicing System) integration; nothing is sent to any government system.
- **Shared dishes are split equally** over every diner at the table (centavo remainders to the first diners so the split adds back exactly). That is the common practice; check current rules for how a group order must be prorated.
- **Service charge base and VAT on service charge are settings**, not assertions (defaults: base = sales net of VAT before the SC/PWD discount; no VAT on the charge). Check with your accountant. Distribution of service charges to staff is out of scope.
- **Not handled:** the choice between a promo discount and the statutory one; the discount's tax deductibility; zero-rated sales (always ₱0.00); percentage tax for non-VAT sellers; buyer-information thresholds; Z-readings and BIR returns.
- Every rate (VAT, discount, service charge) is editable and labelled "check current rules". Issued invoices keep the rates they were computed with. TINs are checked for shape (9 digits plus an optional 3- or 5-digit branch code), not validity.
- A planning and record-keeping aid, not legal or tax advice. Confirm with your Revenue District Office or your accountant.

## License

MIT — see [LICENSE](LICENSE).
