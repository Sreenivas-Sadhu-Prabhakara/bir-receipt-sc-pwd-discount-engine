/* SC/PWD discount & invoice — the local interface.
 *
 * Every rule lives in the Go package behind /api: this file sends the bill and
 * draws the answer. The only arithmetic here is turning a typed peso amount
 * into whole centavos, done on the digits as text so no binary float ever
 * touches money.
 *
 * Everything is built with createElement and textContent, never innerHTML: a
 * diner's name or a dish is whatever was typed, and goes in as text. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  /* A peso amount as typed -> integer centavos, or null. Same rules as the
     server: digits, optional commas, at most two decimals. */
  function toCentavos(raw) {
    var s = String(raw || "").trim().replace(/^₱/, "").replace(/,/g, "").trim();
    var m = /^(\d{0,8})(?:\.(\d{1,2}))?$/.exec(s);
    if (!s || !m || (m[1] === "" && m[2] === undefined)) return null;
    var frac = (m[2] || "").concat("00").slice(0, 2);
    return parseInt(m[1] || "0", 10) * 100 + parseInt(frac, 10);
  }

  /* A percentage as typed -> basis points, or null. */
  function toBps(raw) {
    var s = String(raw || "").trim().replace(/%$/, "").trim();
    var m = /^(\d{1,3})(?:\.(\d{1,2}))?$/.exec(s);
    if (!m) return null;
    var v = parseInt(m[1], 10) * 100 + parseInt((m[2] || "").concat("00").slice(0, 2), 10);
    return v > 10000 ? null : v;
  }

  function bpsText(b) {
    var whole = Math.floor(b / 100), rem = b % 100;
    return rem ? whole + "." + String(rem).padStart(2, "0").replace(/0$/, "") : String(whole);
  }

  function peso(c) {
    var neg = c < 0; c = Math.abs(c);
    var whole = String(Math.floor(c / 100)).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    return (neg ? "−₱" : "₱") + whole + "." + String(c % 100).padStart(2, "0");
  }

  function kindLabel(kind) {
    return kind === "senior" ? "Senior citizen" : kind === "pwd" ? "PWD" : "Regular";
  }

  function timeOf(iso) {
    var m = /T(\d\d:\d\d)/.exec(iso || "");
    return m ? m[1] : "";
  }

  /* ---------- state ---------- */

  var state = null;
  var bill = fresh();

  function fresh() {
    return { diners: [{ kind: "regular", name: "", idNo: "" }], lines: [{ description: "", qty: "1", price: "", diner: 0, notForDiscount: false }] };
  }

  function loadState() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = s.dataFile;
      byId("price-hint").textContent = s.params.vatRegistered
        ? "Menu prices, VAT included. Assign an item to one diner if it was theirs alone."
        : "Menu prices (non-VAT seller). Assign an item to one diner if it was theirs alone.";
      drawSetupWarning();
      fillSettings();
      updateIssueButton();
    });
  }

  function ready() {
    return state && state.seller.registeredName && state.seller.tin && state.series.configured && state.series.remaining > 0;
  }

  function drawSetupWarning() {
    var box = byId("setup-warn");
    var missing = [];
    if (!state.seller.registeredName || !state.seller.tin) missing.push("the business's registered name and TIN");
    if (!state.series.configured) missing.push("the serial number range you are registered to use");
    var text = "";
    if (missing.length) {
      text = "You can work out bills now. To issue invoices, first enter " + missing.join(" and ") + " under Settings.";
    } else if (state.series.remaining === 0) {
      text = "Your registered serial range is used up. Enter the next range under Settings before issuing another invoice.";
    } else if (state.series.low) {
      text = "Only " + state.series.remaining + " invoice numbers left in your registered range. Arrange the next range now.";
    }
    box.textContent = text;
    box.hidden = !text;
  }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  var panels = ["bill", "invoices", "book", "settings", "view"];

  function show(name) {
    tabs.forEach(function (b) { b.setAttribute("aria-pressed", b.getAttribute("data-tab") === name ? "true" : "false"); });
    panels.forEach(function (p) { byId("panel-" + p).hidden = p !== name; });
    if (name === "invoices") loadInvoices();
    if (name === "book") loadBook();
  }
  tabs.forEach(function (b) {
    b.addEventListener("click", function () { flash(""); show(b.getAttribute("data-tab")); });
  });

  /* ---------- the bill form ---------- */

  function input(type, value, label, cls) {
    var i = el("input", cls);
    i.type = type;
    i.value = value;
    i.setAttribute("aria-label", label);
    return i;
  }

  function removeButton(label, fn) {
    var b = el("button", "x", "×");
    b.type = "button";
    b.setAttribute("aria-label", label);
    b.addEventListener("click", fn);
    return b;
  }

  function drawDiners() {
    var host = byId("diners");
    clear(host);
    bill.diners.forEach(function (d, i) {
      var row = el("div", "rowitem diner");
      row.appendChild(el("span", "num0", "#" + (i + 1)));
      var kind = el("select");
      kind.setAttribute("aria-label", "Diner " + (i + 1) + " type");
      ["regular", "senior", "pwd"].forEach(function (k) {
        var o = el("option", null, kindLabel(k));
        o.value = k;
        o.selected = d.kind === k;
        kind.appendChild(o);
      });
      kind.addEventListener("change", function () { d.kind = kind.value; drawDiners(); schedule(); });
      row.appendChild(kind);
      var discounted = d.kind !== "regular";
      var name = input("text", d.name, "Diner " + (i + 1) + " name");
      name.placeholder = discounted ? "Name (required)" : "Name (optional)";
      name.maxLength = 120;
      name.addEventListener("input", function () { d.name = name.value; schedule(); });
      row.appendChild(name);
      var id = input("text", d.idNo, "Diner " + (i + 1) + " ID number");
      id.placeholder = d.kind === "senior" ? "OSCA / senior ID no." : d.kind === "pwd" ? "PWD ID no." : "—";
      id.disabled = !discounted;
      id.maxLength = 60;
      id.addEventListener("input", function () { d.idNo = id.value; schedule(); });
      row.appendChild(id);
      row.appendChild(removeButton("Remove diner " + (i + 1), function () {
        if (bill.diners.length === 1) return flash("A bill needs at least one diner.", "bad");
        bill.diners.splice(i, 1);
        bill.lines.forEach(function (l) { if (l.diner === i + 1) l.diner = 0; else if (l.diner > i + 1) l.diner--; });
        drawDiners(); drawLines(); schedule();
      }));
      host.appendChild(row);
    });
  }

  function addDiner(kind) {
    if (state && bill.diners.length >= state.limits.diners) return flash("That is the most diners one bill can take.", "bad");
    bill.diners.push({ kind: kind, name: "", idNo: "" });
    drawDiners(); drawLines(); schedule();
  }

  function drawLines() {
    var host = byId("lines");
    clear(host);
    bill.lines.forEach(function (l, i) {
      var row = el("div", "rowitem line");
      var desc = input("text", l.description, "Item " + (i + 1) + " description", "desc");
      desc.placeholder = "Dish or drink";
      desc.maxLength = 120;
      desc.addEventListener("input", function () { l.description = desc.value; schedule(); });
      var qty = input("number", l.qty, "Item " + (i + 1) + " quantity");
      qty.min = "1"; qty.step = "1";
      qty.addEventListener("input", function () { l.qty = qty.value; schedule(); });
      var price = input("text", l.price, "Item " + (i + 1) + " unit price in pesos");
      price.inputMode = "decimal";
      price.placeholder = "₱ price";
      price.addEventListener("input", function () {
        l.price = price.value;
        price.setAttribute("aria-invalid", l.price && toCentavos(l.price) === null ? "true" : "false");
        schedule();
      });
      var who = el("select");
      who.setAttribute("aria-label", "Item " + (i + 1) + " is for");
      var shared = el("option", null, "Shared");
      shared.value = "0";
      who.appendChild(shared);
      bill.diners.forEach(function (d, j) {
        var o = el("option", null, "#" + (j + 1) + " " + (d.kind === "regular" ? "" : kindLabel(d.kind)));
        o.value = String(j + 1);
        who.appendChild(o);
      });
      who.value = String(l.diner);
      who.addEventListener("change", function () { l.diner = parseInt(who.value, 10); schedule(); });
      row.appendChild(desc); row.appendChild(qty); row.appendChild(price); row.appendChild(who);
      row.appendChild(removeButton("Remove item " + (i + 1), function () {
        bill.lines.splice(i, 1);
        if (!bill.lines.length) bill.lines.push(fresh().lines[0]);
        drawLines(); schedule();
      }));
      var nfdLabel = el("label", "nfd");
      var nfd = el("input");
      nfd.type = "checkbox";
      nfd.checked = l.notForDiscount;
      nfd.addEventListener("change", function () { l.notForDiscount = nfd.checked; schedule(); });
      nfdLabel.appendChild(nfd);
      nfdLabel.appendChild(document.createTextNode("Not for a senior's or PWD's own consumption (charged in full)"));
      row.appendChild(nfdLabel);
      host.appendChild(row);
    });
  }

  /* The bill as the API wants it, or a reason it cannot be sent yet. */
  function payload() {
    var lines = [];
    for (var i = 0; i < bill.lines.length; i++) {
      var l = bill.lines[i];
      if (!l.description.trim() && !l.price) continue; // an untouched blank row
      var price = toCentavos(l.price);
      var qty = parseInt(l.qty, 10);
      if (!l.description.trim()) return { error: "Item " + (i + 1) + " needs a description." };
      if (price === null) return { error: "Item " + (i + 1) + ": type the price in pesos, e.g. 112 or 112.50." };
      if (!(qty >= 1) || String(qty) !== String(l.qty).trim()) return { error: "Item " + (i + 1) + ": the quantity must be a whole number, 1 or more." };
      lines.push({ description: l.description.trim(), qty: qty, unitPrice: price, diner: l.diner, notForDiscount: l.notForDiscount });
    }
    if (!lines.length) return { error: "" };
    return { bill: { diners: bill.diners.map(function (d) { return { kind: d.kind, name: d.name.trim(), idNo: d.idNo.trim() }; }), lines: lines } };
  }

  var timer = null;
  var lastResult = null;
  function schedule() {
    clearTimeout(timer);
    timer = setTimeout(compute, 150);
  }

  function compute() {
    var p = payload();
    var host = byId("result");
    lastResult = null;
    updateIssueButton();
    if (p.error !== undefined) {
      clear(host);
      host.appendChild(el("p", "empty", p.error || "Add an item to see the bill."));
      return;
    }
    api("POST", "api/compute", p.bill).then(function (res) {
      lastResult = res;
      drawResult(res);
      updateIssueButton();
    }).catch(function (err) {
      clear(host);
      host.appendChild(el("p", "empty", err.message));
    });
  }

  function updateIssueButton() {
    var b = byId("issue");
    b.disabled = !(lastResult && ready());
    b.textContent = state && state.series.nextSerial ? "Issue invoice " + state.series.nextSerial : "Issue invoice";
  }

  function row(table, label, amount, cls) {
    var tr = el("tr", cls);
    tr.appendChild(el("td", null, label));
    tr.appendChild(el("td", "num" + (amount < 0 ? " neg" : ""), peso(amount)));
    table.appendChild(tr);
  }

  function totalsTable(r) {
    var t = el("table", "breakdown");
    var vatReg = r.params.vatRegistered;
    row(t, "Total at menu price", r.gross);
    if (r.vatExempted) row(t, "Less VAT on SC/PWD share (VAT-exempt)", -r.vatExempted, "sub");
    if (r.seniorDiscount) row(t, "Less senior citizen discount " + bpsText(r.params.discountRate) + "%", -r.seniorDiscount, "sub");
    if (r.pwdDiscount) row(t, "Less PWD discount " + bpsText(r.params.discountRate) + "%", -r.pwdDiscount, "sub");
    if (r.serviceCharge) row(t, "Service charge " + bpsText(r.params.serviceChargeRate) + "%", r.serviceCharge, "sub");
    if (r.serviceChargeVat) row(t, "VAT on service charge", r.serviceChargeVat, "sub");
    row(t, "Amount due", r.amountDue, "total");
    var v = el("table", "breakdown");
    if (vatReg) {
      row(v, "VATable sales", r.vatableSales);
      row(v, "VAT " + bpsText(r.params.vatRate) + "%", r.vat);
      row(v, "VAT-exempt sales (SC/PWD, before discount)", r.vatExemptSales);
      row(v, "Zero-rated sales", 0);
    } else {
      row(v, "Non-VAT sales (before discount)", r.nonVatSales);
    }
    return [t, v];
  }

  function drawResult(r) {
    var host = byId("result");
    clear(host);
    var head = el("div", "result-primary");
    head.appendChild(el("div", "k", "Amount due"));
    head.appendChild(el("div", "v", peso(r.amountDue)));
    var off = r.seniorDiscount + r.pwdDiscount + r.vatExempted;
    head.appendChild(el("div", "sub", off ? "SC/PWD relief " + peso(off) + " (VAT exemption " + peso(r.vatExempted) + " + discount " + peso(r.seniorDiscount + r.pwdDiscount) + ")" : "No senior or PWD diner on this bill."));
    host.appendChild(head);
    var tables = totalsTable(r);
    host.appendChild(tables[0]);
    host.appendChild(el("h3", "hint", "How the invoice splits it"));
    host.appendChild(tables[1]);
    var steps = el("ol", "steps2");
    r.steps.forEach(function (s) { steps.appendChild(el("li", null, s)); });
    host.appendChild(steps);
    if (r.wrongWays.length) {
      var w = el("div", "wrong");
      w.appendChild(el("h3", null, "The same SC/PWD share, computed the common wrong ways"));
      var t = el("table", "breakdown");
      r.wrongWays.forEach(function (x) {
        var tr = el("tr");
        tr.appendChild(el("td", null, x.label));
        tr.appendChild(el("td", "num", peso(x.due)));
        tr.appendChild(el("td", "num " + (x.difference > 0 ? "over" : "under"),
          x.difference === 0 ? "same" : (x.difference > 0 ? "overcharges " : "undercharges ") + peso(Math.abs(x.difference))));
        t.appendChild(tr);
      });
      w.appendChild(t);
      host.appendChild(w);
    }
  }

  byId("add-regular").addEventListener("click", function () { addDiner("regular"); });
  byId("add-senior").addEventListener("click", function () { addDiner("senior"); });
  byId("add-pwd").addEventListener("click", function () { addDiner("pwd"); });
  byId("add-line").addEventListener("click", function () {
    if (state && bill.lines.length >= state.limits.lines) return flash("That is the most items one bill can take.", "bad");
    bill.lines.push(fresh().lines[0]);
    drawLines();
  });
  byId("clear").addEventListener("click", function () {
    bill = fresh();
    ["buyer-name", "buyer-tin", "buyer-address"].forEach(function (id) { byId(id).value = ""; });
    drawDiners(); drawLines(); compute(); flash("");
  });

  byId("issue").addEventListener("click", function () {
    var p = payload();
    if (!p.bill) return;
    var buyer = { name: byId("buyer-name").value, tin: byId("buyer-tin").value, address: byId("buyer-address").value };
    byId("issue").disabled = true;
    api("POST", "api/invoice", { bill: p.bill, buyer: buyer }).then(function (inv) {
      byId("clear").click();
      flash("Invoice " + inv.serial + " issued.", "ok");
      return loadState().then(function () { viewInvoice(inv, "bill"); });
    }).catch(function (err) {
      flash(err.message, "bad");
      updateIssueButton();
    });
  });

  /* ---------- invoice view ---------- */

  var backTo = "bill";
  function viewInvoice(inv, from) {
    backTo = from;
    var host = byId("invoice");
    clear(host);
    var r = inv.result;
    var box = el("div", "inv");
    var head = el("div", "head");
    head.appendChild(el("p", "n1", inv.seller.registeredName));
    if (inv.seller.tradeName) head.appendChild(el("p", null, inv.seller.tradeName));
    if (inv.seller.address) head.appendChild(el("p", null, inv.seller.address));
    head.appendChild(el("p", null, (r.params.vatRegistered ? "VAT REG TIN " : "NON-VAT REG TIN ") + inv.seller.tin));
    box.appendChild(head);
    var title = el("div", "title");
    title.appendChild(el("span", null, "SALES INVOICE"));
    title.appendChild(el("span", "serial", "No. " + inv.serial));
    box.appendChild(title);
    if (inv.void) box.appendChild(el("div", "voidmark", "VOID — " + inv.voidReason));
    var dl = el("dl");
    function pair(k, v) { if (!v) return; dl.appendChild(el("dt", null, k)); dl.appendChild(el("dd", null, v)); }
    pair("Date", inv.issuedAt.replace("T", " ").slice(0, 16));
    pair("Sold to", inv.buyer.name);
    pair("TIN", inv.buyer.tin);
    pair("Address", inv.buyer.address);
    box.appendChild(dl);

    var items = el("table", "breakdown");
    var hr = el("tr");
    ["Item", "Qty", "Unit price", "Amount"].forEach(function (h, i) { hr.appendChild(el("th", i ? "num" : null, h)); });
    items.appendChild(hr);
    r.lines.forEach(function (l) {
      var tr = el("tr");
      tr.appendChild(el("td", null, l.description + (l.diner ? " (#" + l.diner + ")" : "")));
      tr.appendChild(el("td", "num", l.qty));
      tr.appendChild(el("td", "num", peso(l.unitPrice)));
      tr.appendChild(el("td", "num", peso(l.amount)));
      items.appendChild(tr);
    });
    box.appendChild(items);
    var tables = totalsTable(r);
    box.appendChild(tables[0]);
    box.appendChild(tables[1]);

    var disc = r.shares.filter(function (s) { return s.kind !== "regular"; });
    if (disc.length) {
      var sig = el("div", "sig");
      disc.forEach(function (s) {
        sig.appendChild(el("p", null, kindLabel(s.kind) + ": " + s.name + " · ID " + s.idNo + " · share " + peso(s.gross) + ", discount " + peso(s.discount)));
        sig.appendChild(el("div", "sl", "Signature"));
      });
      box.appendChild(sig);
    }
    box.appendChild(el("p", "foot2", "Computed with an Open MSME tool. The invoice of record is the one issued under your own BIR registration; check its required contents with your Revenue District Office."));
    host.appendChild(box);
    panels.forEach(function (p) { byId("panel-" + p).hidden = p !== "view"; });
  }

  byId("view-back").addEventListener("click", function () { show(backTo); });
  byId("view-print").addEventListener("click", function () { window.print(); });

  /* ---------- invoices list ---------- */

  function loadInvoices() {
    var day = byId("inv-day").value || (state && state.today) || "";
    api("GET", "api/invoices?day=" + encodeURIComponent(day)).then(function (out) {
      var body = byId("inv-table").querySelector("tbody");
      clear(body);
      byId("inv-empty").hidden = out.invoices.length > 0;
      out.invoices.forEach(function (inv) {
        var tr = el("tr", inv.void ? "void" : null);
        tr.appendChild(el("td", null, inv.serial));
        tr.appendChild(el("td", null, timeOf(inv.issuedAt)));
        tr.appendChild(el("td", null, inv.diners));
        tr.appendChild(el("td", null, inv.discounted || "—"));
        tr.appendChild(el("td", "num", peso(inv.amountDue)));
        var st = el("td", "status");
        if (inv.void) { st.appendChild(el("span", "badge void", "void")); st.title = inv.voidReason; } else st.textContent = "issued";
        tr.appendChild(st);
        var acts = el("td", "acts");
        var view = el("button", null, "View");
        view.type = "button";
        view.addEventListener("click", function () {
          api("GET", "api/invoice?serial=" + encodeURIComponent(inv.serial)).then(function (full) { viewInvoice(full, "invoices"); })
            .catch(function (err) { flash(err.message, "bad"); });
        });
        acts.appendChild(view);
        if (!inv.void) {
          var reason = el("input");
          reason.type = "text";
          reason.placeholder = "reason to void";
          reason.setAttribute("aria-label", "Reason to void " + inv.serial);
          var go = el("button", null, "Void");
          go.type = "button";
          go.addEventListener("click", function () {
            api("POST", "api/void", { serial: inv.serial, reason: reason.value }).then(function () {
              flash("Invoice " + inv.serial + " voided. Its number stays used.", "ok");
              loadInvoices();
            }).catch(function (err) { flash(err.message, "bad"); });
          });
          acts.appendChild(document.createTextNode(" "));
          acts.appendChild(reason);
          acts.appendChild(document.createTextNode(" "));
          acts.appendChild(go);
        }
        tr.appendChild(acts);
        body.appendChild(tr);
      });
    }).catch(function (err) { flash(err.message, "bad"); });
  }
  byId("inv-day").addEventListener("change", loadInvoices);

  /* ---------- sales book ---------- */

  function loadBook() {
    var from = byId("book-from").value, to = byId("book-to").value;
    var q = "?from=" + encodeURIComponent(from) + "&to=" + encodeURIComponent(to);
    byId("book-csv").href = "api/salesbook.csv" + q;
    api("GET", "api/salesbook" + q).then(function (out) {
      var body = byId("book-table").querySelector("tbody");
      clear(body);
      byId("book-empty").hidden = out.rows.length > 0;
      out.rows.concat(out.rows.length ? [out.total] : []).forEach(function (d) {
        var tr = el("tr", d.day === "Total" ? "total" : null);
        tr.appendChild(el("td", null, d.day));
        tr.appendChild(el("td", null, d.firstSerial + (d.lastSerial !== d.firstSerial ? " – " + d.lastSerial : "")));
        tr.appendChild(el("td", "num", d.issued));
        tr.appendChild(el("td", "num", d.voided));
        [d.vatableSales, d.vat, d.vatExemptSales, d.nonVatSales, d.seniorDiscount, d.pwdDiscount, d.serviceCharge + d.serviceChargeVat, d.amountDue]
          .forEach(function (v) { tr.appendChild(el("td", "num", peso(v))); });
        body.appendChild(tr);
      });
    }).catch(function (err) { flash(err.message, "bad"); });
  }
  byId("book-from").addEventListener("change", function () {
    if (byId("book-to").value < byId("book-from").value) byId("book-to").value = byId("book-from").value;
    loadBook();
  });
  byId("book-to").addEventListener("change", loadBook);

  /* ---------- settings ---------- */

  function fillSettings() {
    var s = state;
    byId("s-name").value = s.seller.registeredName;
    byId("s-trade").value = s.seller.tradeName;
    byId("s-tin").value = s.seller.tin;
    byId("s-address").value = s.seller.address;
    fillParams(s.params);
    byId("r-prefix").value = s.series.prefix;
    byId("r-first").value = s.series.first || "";
    byId("r-last").value = s.series.last || "";
    byId("r-next").value = s.series.configured ? s.series.next : "";
    byId("r-auth").value = s.series.authority;
    var st = byId("series-status");
    st.className = "series-status" + (s.series.low ? " low" : "");
    st.textContent = !s.series.configured ? "No range entered yet."
      : s.series.remaining === 0 ? "This range is used up."
      : "Next invoice: " + s.series.nextSerial + " · " + s.series.remaining + " numbers left.";
  }

  function fillParams(p) {
    byId("p-vatreg").checked = p.vatRegistered;
    byId("p-scvat").checked = p.serviceChargeVat;
    byId("p-vat").value = bpsText(p.vatRate);
    byId("p-disc").value = bpsText(p.discountRate);
    byId("p-sc").value = bpsText(p.serviceChargeRate);
    byId("p-scbase").value = p.serviceChargeBase;
  }

  function saveSettings(body, what) {
    return api("PUT", "api/settings", body).then(function () {
      flash(what + " saved.", "ok");
      return loadState().then(compute);
    }).catch(function (err) { flash(err.message, "bad"); });
  }

  byId("seller-form").addEventListener("submit", function (e) {
    e.preventDefault();
    saveSettings({ seller: { registeredName: byId("s-name").value, tradeName: byId("s-trade").value, tin: byId("s-tin").value, address: byId("s-address").value } }, "Business details");
  });

  byId("params-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var vat = toBps(byId("p-vat").value), disc = toBps(byId("p-disc").value), sc = toBps(byId("p-sc").value);
    if (vat === null || disc === null || sc === null) return flash("Each rate must be a percentage from 0 to 100, at most two decimals.", "bad");
    saveSettings({ params: { vatRegistered: byId("p-vatreg").checked, vatRate: vat, discountRate: disc, serviceChargeRate: sc,
      serviceChargeBase: byId("p-scbase").value, serviceChargeVat: byId("p-scvat").checked } }, "Rates");
  });
  byId("p-defaults").addEventListener("click", function () { if (state) fillParams(state.defaults); });

  byId("series-form").addEventListener("submit", function (e) {
    e.preventDefault();
    function n(id) { var v = byId(id).value.trim(); return v === "" ? 0 : parseInt(v, 10); }
    saveSettings({ series: { prefix: byId("r-prefix").value, first: n("r-first"), last: n("r-last"), next: n("r-next"), authority: byId("r-auth").value } }, "Serial range");
  });

  /* ---------- start ---------- */

  drawDiners();
  drawLines();
  loadState().then(function () {
    byId("inv-day").value = state.today;
    byId("book-from").value = state.today.slice(0, 8) + "01";
    byId("book-to").value = state.today;
    compute();
  }).catch(function (err) { flash("Could not reach the tool: " + err.message, "bad"); });
})();
