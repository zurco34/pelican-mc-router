(() => {
 "use strict";
 const table = document.getElementById("diagnostics-table");
 if (!table) return;
 const search = document.getElementById("diagnostics-search");
 const filter = document.getElementById("diagnostics-filter");
 const feedback = document.getElementById("diagnostics-feedback");
 const apply = () => {
  let count = 0;
  for (const row of table.querySelectorAll("tbody tr[data-state]")) {
   row.hidden = !row.textContent.toLowerCase().includes(search.value.trim().toLowerCase()) || (filter.value !== "all" && row.dataset.state !== filter.value);
   if (!row.hidden) count++;
  }
  document.getElementById("diagnostics-no-results").hidden = count !== 0;
 };
 search.addEventListener("input", apply);
 filter.addEventListener("change", apply);
 document.getElementById("diagnostics-reload").addEventListener("click", () => location.reload());
 for (const button of table.querySelectorAll("[data-diagnose]")) button.addEventListener("click", async () => {
  for (const b of table.querySelectorAll("[data-diagnose]")) b.disabled = true;
  feedback.textContent = "Testing connection from the control-plane network…";
  try {
   const response = await fetch("/api/v1/servers/" + encodeURIComponent(button.dataset.diagnose) + "/diagnostics", {method:"POST",mode:"same-origin",referrerPolicy:"same-origin",redirect:"error",headers:{"X-Pelican-MC-Router-CSRF":"1"}});
   if (response.ok) {location.reload();return;}
   const data = await response.json();feedback.textContent = data.error || "Could not complete diagnostics.";
  } catch {feedback.textContent = "Could not confirm the test. Reload cached results.";}
  finally {for (const b of table.querySelectorAll("[data-diagnose]")) b.disabled = false;}
 });
})();
