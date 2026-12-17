(() => {
  const form = document.getElementById("panel-form");
  if (!form) return;
  const editor = document.getElementById("panel-editor");
  const heading = document.getElementById("panel-editor-title");
  const message = document.getElementById("panel-message");
  const fields = form.elements;
  const remove = document.getElementById("remove-panel");
  let previous = null;
  let trigger = null;

  function open(value, button) {
    trigger = button;
    previous = value;
    form.reset();
    message.textContent = "";
    heading.textContent = value ? "Configure " + value.name : "Add panel";
    remove.hidden = !value || value.enabled;
    fields.api_key.required = !value;
    if (value) {
      fields.panel_name.value = value.name;
      fields.url.value = value.url;
      fields.base_domain.value = value.base_domain;
      fields.egg_ids.value = (value.discovery.egg_ids || []).join(", ");
      fields.node_fallbacks.value = Object.entries(value.discovery.node_fallbacks || {}).map(([id, host]) => id + " = " + host).join("\n");
      fields.enabled.checked = value.enabled;
    }
    editor.hidden = false;
    heading.focus();
  }

  function input() {
    const fallbacks = {};
    for (const line of fields.node_fallbacks.value.trim().split("\n")) {
      if (!line.trim()) continue;
      const parts = line.match(/^\s*([1-9]\d*)\s*=\s*(\S+)\s*$/);
      if (!parts || Object.hasOwn(fallbacks, parts[1])) throw new Error("Enter each wildcard fallback as a unique node ID = host pair.");
      fallbacks[parts[1]] = parts[2];
    }
    const eggIDs = fields.egg_ids.value.trim().split(",").map(value => value.trim()).filter(Boolean);
    if (eggIDs.some(id => !/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id)))) {
      throw new Error("Enter positive Minecraft egg IDs separated by commas.");
    }
    return {
      id: previous ? previous.id : "", revision: previous ? previous.revision : 0,
      name: fields.panel_name.value, url: fields.url.value, base_domain: fields.base_domain.value,
      api_key: credentialValue(fields.api_key), enabled: fields.enabled.checked,
      discovery: {egg_ids: eggIDs.map(Number), node_fallbacks: fallbacks}
    };
  }

  async function submit(action) {
    let data;
    try {
      if (action === "remove") {
        if (!window.confirm("Remove " + previous.name + "? Its stable panel identity will be retired.")) return;
        data = {revision: previous.revision};
      } else {
        if (!form.reportValidity()) return;
        data = input();
        if (action === "save" && previous && previous.enabled && !data.enabled &&
            !window.confirm("Disable " + previous.name + " and withdraw its managed routes?")) return;
      }
    } catch (error) {
      message.textContent = error.message;
      return;
    }
    const suffix = action === "test" ? "/test" : action === "remove" ? "/" + encodeURIComponent(previous.id) : "";
    const method = action === "test" ? "POST" : action === "remove" ? "DELETE" : "PUT";
    const fieldset = document.getElementById("panel-fields");
    fieldset.disabled = true;
    message.textContent = action === "test" ? "Checking panel permissions…" : "Saving panel and reconciling routes…";
    try {
      const response = await fetch("/api/v1/panels" + suffix, {
        method, mode: "same-origin", referrerPolicy: "same-origin", redirect: "error",
        headers: {"Content-Type": "application/json", "X-Pelican-MC-Router-CSRF": "1"},
        body: JSON.stringify(data)
      });
      if (!response.ok) {
        const failure = await response.json().catch(() => ({}));
        message.textContent = failure.error || "Panel operation unavailable.";
      } else if (action === "test") {
        message.textContent = "Connection and required Application API permissions verified.";
      } else {
        window.location.reload();
      }
    } catch {
      message.textContent = "Connection interrupted. Reload the panel list to confirm the current settings.";
    } finally {
      fieldset.disabled = false;
    }
  }

  const add = document.getElementById("add-panel");
  add.addEventListener("click", () => open(null, add));
  for (const button of document.querySelectorAll(".edit-panel")) {
    button.addEventListener("click", () => open(JSON.parse(button.dataset.panel), button));
  }
  document.getElementById("cancel-panel").addEventListener("click", () => {
    editor.hidden = true;
    form.reset();
    trigger.focus();
  });
  document.getElementById("test-panel").addEventListener("click", () => submit("test"));
  remove.addEventListener("click", () => submit("remove"));
  form.addEventListener("submit", event => {
    event.preventDefault();
    submit("save");
  });
})();
