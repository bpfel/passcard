// Form checks for visitors: errors shown next to the fields, and a
// proof-of-work spam check: find n with SHA-256(salt + n) == challenge.
// Runs in the visitor's browser; nothing leaves it but the answer.
(() => {
  const form = document.querySelector(".pow-form");
  if (!form) return;
  const field = form.querySelector("input[name=pow]");
  const status = form.querySelector(".pow-status");
  const button = form.querySelector("button[type=submit]");
  const hex = (buf) => Array.from(new Uint8Array(buf), (b) => b.toString(16).padStart(2, "0")).join("");
  const enc = new TextEncoder();
  let done = false;
  const solve = async () => {
    const res = await fetch("/api/pow", { cache: "no-store" });
    if (!res.ok) throw new Error("challenge " + res.status);
    const ch = await res.json();
    // Hash in batches: one await per hash is slow, a batch runs in parallel.
    const batch = 500;
    for (let start = 0; start <= ch.max; start += batch) {
      const ns = [];
      for (let n = start; n < start + batch && n <= ch.max; n++) ns.push(n);
      const sums = await Promise.all(ns.map((n) => crypto.subtle.digest("SHA-256", enc.encode(ch.salt + n))));
      const i = sums.findIndex((d) => hex(d) === ch.challenge);
      if (i >= 0) {
        field.value = btoa(JSON.stringify({ ...ch, number: ns[i] }));
        done = true;
        return;
      }
    }
    throw new Error("no solution");
  };
  let started = solve().catch(() => {});

  // Without this script the browser's own validation still applies.
  form.noValidate = true;
  const fields = Array.from(form.querySelectorAll(".field"));
  const controls = (f) => Array.from(f.querySelectorAll("input, textarea"));
  const check = (f) => {
    const ok = controls(f).every((c) => c.checkValidity());
    f.querySelector(".field-error")?.toggleAttribute("hidden", ok);
    for (const c of controls(f)) ok ? c.removeAttribute("aria-invalid") : c.setAttribute("aria-invalid", "true");
    return ok;
  };
  for (const f of fields) {
    // Once a field is marked wrong, clear the mark as soon as it is right.
    f.addEventListener("input", () => { if (f.querySelector("[aria-invalid]")) check(f); });
  }
  form.querySelector("[aria-invalid]")?.focus(); // errors found by the server

  form.addEventListener("submit", (e) => {
    const bad = fields.filter((f) => !check(f));
    if (bad.length) {
      e.preventDefault();
      controls(bad[0])[0].focus();
      return;
    }
    if (done) return;
    e.preventDefault();
    button.disabled = true;
    status.textContent = status.dataset.checking;
    started.then(() => {
      button.disabled = false;
      status.textContent = done ? "" : status.dataset.failed;
      if (done) form.submit();
      else started = solve().catch(() => {}); // ready for another try
    });
  });
})();
