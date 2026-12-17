(() => {
  "use strict";
  const search = document.getElementById("discovery-search");
  if (search) search.addEventListener("input", () => {
    for (const row of document.querySelectorAll("#discovery-table tbody tr")) {
      row.hidden = !row.textContent.toLowerCase().includes(search.value.trim().toLowerCase());
    }
  });
  const form = document.getElementById("discovery-settings");
  if (!form) return;
  const result = document.getElementById("discovery-result");
  form.addEventListener("submit", async event => {
    event.preventDefault();
    const eggIDs = form.elements.egg_ids.value.split(",").map(v => v.trim()).filter(Boolean).map(Number);
    const nodes = {};
    for (const line of form.elements.node_fallbacks.value.split("\n").map(v => v.trim()).filter(Boolean)) {
      const parts = line.split("=").map(v => v.trim());
      if (parts.length !== 2 || !/^[1-9][0-9]*$/.test(parts[0]) || !parts[1] || Object.hasOwn(nodes, parts[0])) {
        result.textContent = "Use one unique positive node ID = host on each line.";
        return;
      }
      nodes[parts[0]] = parts[1];
    }
    if (eggIDs.some(v => !Number.isSafeInteger(v) || v < 1)) {
      result.textContent = "Egg IDs must be positive integers.";
      return;
    }
    const button = form.querySelector('[type="submit"]');
    button.disabled = true;
    result.textContent = "Saving discovery rules…";
    try {
      const response = await fetch("/api/v1/discovery/settings", {
        method: "PUT", mode: "same-origin", referrerPolicy: "same-origin", redirect: "error",
        headers: { "Content-Type": "application/json", "X-Pelican-MC-Router-CSRF": "1" },
        body: JSON.stringify({ revision: Number(form.dataset.revision), egg_ids: eggIDs, node_fallbacks: nodes })
      });
      const data = await response.json();
      if (!response.ok) { result.textContent = data.error || "Could not save rules."; return; }
      form.dataset.revision = String(data.revision);
      result.textContent = "Rules saved. Run discovery to apply them.";
    } catch { result.textContent = "Could not confirm the save. Reload to check the revision."; }
    finally { button.disabled = false; }
  });
  document.getElementById("discovery-refresh").addEventListener("click", async event => {
    const button = event.currentTarget;
    button.disabled = true;
    result.textContent = "Running discovery…";
    try {
      const response = await fetch("/api/v1/dashboard/reconcile", {
        method: "POST", mode: "same-origin", referrerPolicy: "same-origin", redirect: "error",
        headers: { "X-Pelican-MC-Router-CSRF": "1" }
      });
      if (response.status === 401 || response.status === 403) {result.textContent = "Operator access required."; return;}
      if (response.status === 429) {result.textContent = "Wait before running discovery again."; return;}
      location.reload();
    } catch { result.textContent = "Could not confirm discovery. Reload to check the last attempt."; }
    finally {button.disabled = false;}
  });
})();
