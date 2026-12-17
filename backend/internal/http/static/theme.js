(() => {
  "use strict";
  const key = "pelican-mc-router-theme";
  const root = document.documentElement;
  const toggle = document.getElementById("theme-toggle");

  function apply(theme) {
    if (theme === "light" || theme === "dark") root.dataset.theme = theme;
    else delete root.dataset.theme; // CSS follows the system, including live changes.
    toggle.value = root.dataset.theme || "system";
  }

  apply(root.dataset.theme);
  toggle.addEventListener("change", () => {
    const next = toggle.value;
    apply(next);
    try {
      localStorage.setItem(key,next);
    } catch {
      // The current page still works without browser storage.
    }
  });
  window.addEventListener("storage", event => {
    if (event.key === key || event.key === null) apply(event.newValue);
  });
  window.addEventListener("pageshow", event => {
    if (event.persisted) {
      try {
        apply(localStorage.getItem(key));
      } catch {}
    }
  });

})();
