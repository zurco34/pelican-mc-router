(() => {
  "use strict";

  const navigation = document.getElementById("navigation");
  const navToggle = document.getElementById("nav-toggle");
  const mobile = matchMedia("(max-width: 760px)");
  function setNavigation(expanded) {
    navigation.classList.toggle("collapsed", !expanded);
    navToggle.setAttribute("aria-expanded", String(expanded));
  }
  setNavigation(!mobile.matches);
  mobile.addEventListener("change", () => setNavigation(!mobile.matches));
  navToggle.addEventListener("click", () => {
    setNavigation(navigation.classList.contains("collapsed"));
  });
  navigation.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      setNavigation(false);
      navToggle.focus();
    }
  });

  const feedback = document.getElementById("copy-feedback");
  let clearFeedback;
  document.addEventListener("click", async event => {
    const button = event.target.closest("button[data-copy]");
    if (!button) return;
    try {
      await navigator.clipboard.writeText(button.dataset.copy);
      feedback.textContent = "Copied to clipboard.";
    } catch {
      feedback.textContent = "Clipboard unavailable. Select the text and copy it manually.";
    }
    clearTimeout(clearFeedback);
    clearFeedback = setTimeout(() => { feedback.textContent = ""; }, 4000);
  });

  const table = document.querySelector("table[data-inventory]");
  if (table) {
    const body = table.tBodies[0];
    const search = document.getElementById("inventory-search");
    const filter = document.getElementById("inventory-filter");
    const panel = document.getElementById("inventory-panel");
    const count = document.getElementById("visible-count");
    const mobileSort = document.getElementById("inventory-sort");
    const reverse = document.getElementById("reverse-sort");
    const rows = Array.from(body.rows);
    const terms = new Map(rows.map(row => [
      row, (row.dataset.uuid + " " + row.textContent).toLowerCase()
    ]));

    function update() {
      const query = search.value.trim().toLowerCase();
      let visible = 0;
      for (const row of rows) {
        const matches = filter.value === "all" || row.dataset.state === filter.value ||
          (filter.value === "excluded" && row.hasAttribute("data-excluded"));
        row.hidden = !matches || (panel.value !== "all" && row.dataset.panel !== panel.value) || !terms.get(row).includes(query);
        if (!row.hidden) visible++;
      }
      document.getElementById("no-results").hidden = visible > 0;
      count.textContent = visible + " of " + rows.length + (rows.length === 1 ? " server" : " servers");
    }

    const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
    const headers = Array.from(table.tHead.rows[0].cells);
    function sort(index, ascending) {
      for (const header of headers) header.removeAttribute("aria-sort");
      const direction = ascending ? "ascending" : "descending";
      headers[index].setAttribute("aria-sort", direction);
      mobileSort.value = String(index);
      reverse.classList.toggle("descending", !ascending);
      reverse.setAttribute("aria-label", "Sorted " + direction + ". Reverse sort order");
      rows.sort((a, b) => (ascending ? 1 : -1) * collator.compare(
        a.cells[index].dataset.sortValue, b.cells[index].dataset.sortValue
      ));
      for (const row of rows) body.append(row);
    }
    function reverseOrSelect(index) {
      sort(index, headers[index].getAttribute("aria-sort") !== "ascending");
    }
    for (const button of table.querySelectorAll("button[data-sort]")) {
      button.addEventListener("click", () => reverseOrSelect(button.dataset.sort));
    }
    mobileSort.addEventListener("change", () => sort(mobileSort.value, true));
    reverse.addEventListener("click", () => reverseOrSelect(mobileSort.value));
    search.addEventListener("input", update);
    filter.addEventListener("change", update);
    panel.addEventListener("change", update);
    document.getElementById("clear-filters").addEventListener("click", () => {
      search.value = "";
      filter.value = "all";
      panel.value = "all";
      update();
      search.focus();
    });
    window.addEventListener("pageshow", update);
    sort(0, true);
    update();
  }

  const reconcile = document.getElementById("reconcile");
  if (reconcile) reconcile.addEventListener("click", async () => {
    const result = document.getElementById("reconcile-result");
    reconcile.disabled = true;
    result.classList.remove("ok");
    result.textContent = "Reconciling…";
    try {
      const response = await fetch("/api/v1/dashboard/reconcile", {
        method: "POST",
        mode: "same-origin",
        referrerPolicy: "same-origin",
        redirect: "error",
        headers: { "X-Pelican-MC-Router-CSRF": "1" }
      });
      if (response.ok && response.headers.get("content-type")?.includes("application/json")) {
        result.classList.add("ok");
        result.textContent = "Reconciliation completed. ";
        const link = document.createElement("a");
        link.href = "/dashboard";
        link.textContent = "Refresh overview";
        result.append(link);
      } else if (response.status === 429) {
        result.textContent = "Too many requests. Wait before retrying.";
      } else if ([401, 403].includes(response.status)) {
        result.textContent = "Operator access required. Check your sign-in.";
      } else {
        result.textContent = "Reconciliation unavailable. Refresh the overview to check the latest status.";
      }
    } catch {
      result.textContent = "Could not confirm reconciliation. Check your connection and refresh the overview.";
    } finally {
      reconcile.disabled = false;
    }
  });
})();
