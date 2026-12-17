(() => {
  "use strict";
  const form = document.getElementById("public-settings");
  if (!form) return;
  const entries = document.getElementById("public-entries");
  const template = document.getElementById("public-entry-template");
  const feedback = document.getElementById("public-feedback");
  const add = document.getElementById("public-add");
  const choices = new Map(JSON.parse(document.getElementById("public-server-choices").value).map(item => [item.id, item]));
  function addEntry(saved = {}) {
    if (entries.children.length >= 32) return;
    const row = template.content.firstElementChild.cloneNode(true);
    const fields = row.elements;
    fields.server.append(new Option("Select a Minecraft server", ""));
    for (const item of choices.values()) fields.server.append(new Option(item.name, item.id));
    if (saved.id && !choices.has(saved.id)) fields.server.append(new Option("Unavailable server", saved.id));
    fields.server.value = saved.id || "";
    function showAddresses(previous) {
      const choice = choices.get(fields.server.value);
      const addresses = [...(choice?.domains ?? [])];
      if (previous && !addresses.includes(previous)) addresses.push(previous);
      fields.address.replaceChildren(...addresses.map(address => new Option(address, address)));
      if (previous) fields.address.value = previous;
      fields.public_name.value = previous ? saved.name : choice?.name || "";
    }
    showAddresses(saved.address);
    fields.server.addEventListener("change", () => showAddresses(""));
    row.querySelector("[data-public-remove]").addEventListener("click", () => {
      row.remove();
      add.focus();
    });
    entries.append(row);
    return row;
  }
  for (const saved of JSON.parse(document.getElementById("public-saved-entries").value)) addEntry(saved);
  add.addEventListener("click", () => addEntry()?.elements.server.focus());
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (!confirm(form.elements.enabled.checked ? "Publish these selected names and connection addresses?" : "Disable the public status page?")) return;
    const payload = {
      revision: Number(form.dataset.revision),
      enabled: form.elements.enabled.checked, title: form.elements.title.value.trim(),
      description: form.elements.description.value.trim(),
      show_players: form.elements.players.checked, show_version: form.elements.version.checked,
      servers: [...entries.children].map(row => ({
        id: row.elements.server.value, name: row.elements.public_name.value.trim(), address: row.elements.address.value
      }))
    };
    const group = form.querySelector("fieldset");
    group.disabled = true;
    feedback.textContent = "Saving publication settings…";
    try {
      const response = await fetch("/api/v1/public-status", {
        method:"PUT", mode:"same-origin", referrerPolicy:"same-origin", redirect:"error",
        headers:{"Content-Type":"application/json","X-Pelican-MC-Router-CSRF":"1"},
        body:JSON.stringify(payload)
      });
      const saved = await response.json();
      if (!response.ok) throw new Error(saved.error);
      form.dataset.revision = saved.revision;
      feedback.textContent = saved.enabled ? "Saved. The selected servers are published at /status." : "Saved. The public page is disabled.";
    } catch (error) {
      feedback.textContent = error.message || "Could not save publication settings.";
    } finally {
      group.disabled = false;
    }
  });
})();
