(() => {
  const key = "pelican-mc-router-theme";
  try {
    const theme = localStorage.getItem(key);
    if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
  } catch {
    // CSS uses the system preference when site data is blocked.
  }
})();
