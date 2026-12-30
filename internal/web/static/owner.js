// passcard Owner app: passkeys, offline support, remembered share choice.
// Loaded only on /owner/ pages. No dependencies.
"use strict";

const b64u = {
  enc(buf) {
    const s = String.fromCharCode(...new Uint8Array(buf));
    return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  },
  dec(str) {
    const s = atob(str.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((str.length + 3) % 4));
    return Uint8Array.from(s, (c) => c.charCodeAt(0)).buffer;
  },
};

async function api(path, body) {
  const r = await fetch(path, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : "{}",
  });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || "Request failed (" + r.status + ")");
  return data;
}

function showError(msg) {
  const el = document.querySelector(".js-error");
  if (el) { el.textContent = msg; el.hidden = false; }
}

async function register() {
  const opts = await api("/owner/api/register/begin");
  const pk = opts.publicKey;
  pk.challenge = b64u.dec(pk.challenge);
  pk.user.id = b64u.dec(pk.user.id);
  (pk.excludeCredentials || []).forEach((c) => { c.id = b64u.dec(c.id); });
  const cred = await navigator.credentials.create({ publicKey: pk });
  const res = await api("/owner/api/register/finish", {
    id: cred.id, rawId: b64u.enc(cred.rawId), type: cred.type,
    response: {
      attestationObject: b64u.enc(cred.response.attestationObject),
      clientDataJSON: b64u.enc(cred.response.clientDataJSON),
      transports: cred.response.getTransports ? cred.response.getTransports() : [],
    },
    clientExtensionResults: cred.getClientExtensionResults(),
  });
  location.href = res.next;
}

async function login() {
  const opts = await api("/owner/api/login/begin");
  const pk = opts.publicKey;
  pk.challenge = b64u.dec(pk.challenge);
  (pk.allowCredentials || []).forEach((c) => { c.id = b64u.dec(c.id); });
  const cred = await navigator.credentials.get({ publicKey: pk });
  const res = await api("/owner/api/login/finish", {
    id: cred.id, rawId: b64u.enc(cred.rawId), type: cred.type,
    response: {
      authenticatorData: b64u.enc(cred.response.authenticatorData),
      clientDataJSON: b64u.enc(cred.response.clientDataJSON),
      signature: b64u.enc(cred.response.signature),
      userHandle: cred.response.userHandle ? b64u.enc(cred.response.userHandle) : null,
    },
    clientExtensionResults: cred.getClientExtensionResults(),
  });
  location.href = res.next;
}

document.addEventListener("click", (e) => {
  const sh = e.target.closest("[data-share-url]");
  if (sh) {
    const url = sh.dataset.shareUrl;
    if (navigator.share) navigator.share({ title: sh.dataset.shareTitle || "", url }).catch(() => {});
    else navigator.clipboard.writeText(url).then(() => { sh.textContent = "Link copied"; });
    return;
  }
  const btn = e.target.closest("[data-passkey]");
  if (!btn) return;
  if (!window.PublicKeyCredential) { showError("This browser does not support passkeys."); return; }
  btn.disabled = true;
  (btn.dataset.passkey === "login" ? login() : register())
    .catch((err) => showError(err.name === "NotAllowedError" ? "Cancelled." : err.message))
    .finally(() => { btn.disabled = false; });
});

// What cannot be undone asks first.
document.addEventListener("submit", (e) => {
  const question = e.target.dataset.confirm;
  if (question && !window.confirm(question)) e.preventDefault();
});

// Remember the last Contact Card choice, so "Share" opens it directly.
document.addEventListener("DOMContentLoaded", () => {
  const remembered = document.querySelector("[data-remember-share]");
  if (remembered) localStorage.setItem("lastShare", remembered.dataset.rememberShare);
  const last = localStorage.getItem("lastShare");
  if (last && last.startsWith("/owner/share/")) {
    document.querySelectorAll("a[data-last-share]").forEach((a) => { a.href = last; });
  }
  document.querySelectorAll("input.copy").forEach((i) => i.addEventListener("focus", () => i.select()));
  if (!navigator.onLine) document.querySelectorAll(".offline-note").forEach((n) => { n.hidden = false; });
  if (!window.matchMedia("(display-mode: standalone)").matches) {
    document.querySelectorAll(".install-hint").forEach((n) => { n.hidden = false; });
  }
});

// Push notifications for new requests and opened Passes.
const pushKey = (s) => {
  const raw = atob(s.replace(/-/g, "+").replace(/_/g, "/"));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
async function pushSetup() {
  const save = (sub) => fetch("/owner/api/push/subscribe", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(sub) });
  const on = document.querySelector("[data-push=enable]");
  const test = document.querySelector("[data-push=test]");
  const state = document.querySelector(".push-state");
  if (!on || !("PushManager" in window) || !("serviceWorker" in navigator)) return;
  const reg = await navigator.serviceWorker.ready;
  const show = (sub) => {
    on.hidden = !!sub && Notification.permission === "granted";
    test.hidden = !sub;
    state.textContent = sub ? "Notifications are on for this device." : "";
  };
  const have = await reg.pushManager.getSubscription();
  // The server forgets a device that signed out. Tell it again after the next sign-in.
  if (have) await save(have).catch(() => {});
  show(have);
  on.addEventListener("click", async () => {
    try {
      const { key } = await fetch("/owner/api/push/key").then((r) => r.json());
      const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: pushKey(key) });
      const res = await save(sub);
      if (!res.ok) throw new Error("could not save the subscription");
      show(sub);
    } catch (err) {
      showError(err.message);
    }
  });
  test.addEventListener("click", () => fetch("/owner/api/push/test", { method: "POST" }));
}
document.addEventListener("DOMContentLoaded", () => { pushSetup().catch(() => {}); });

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/owner/sw.js", { scope: "/owner/" }).then(() => navigator.serviceWorker.ready).then((reg) => {
    if (document.querySelector(".owner-nav") && navigator.onLine) reg.active.postMessage("save"); // signed in
  }).catch(() => {});
}
