// Adds "hello: waved" to the log of the visitor's Pass.
document.querySelector("button").addEventListener("click", (e) => {
  fetch("event", { method: "POST", body: "waved" });
  e.target.textContent = "👋";
  e.target.disabled = true;
});
