// Proof-of-work spam check: find n with SHA-256(salt + n) == challenge.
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
    status.textContent = status.dataset.checking;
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
        status.textContent = status.dataset.ready;
        return;
      }
    }
    throw new Error("no solution");
  };
  const started = solve().catch(() => { status.textContent = ""; });
  form.addEventListener("submit", (e) => {
    if (done) return;
    e.preventDefault();
    button.disabled = true;
    started.then(() => { button.disabled = false; if (done) form.submit(); });
  });
})();
