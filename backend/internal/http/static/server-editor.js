(() => {
  "use strict";

  const open = document.getElementById("open-server-editor");
  if (!open) return;

  const dialog = document.getElementById("server-editor");
  const form = document.getElementById("server-form");
  const fields = form.elements;
  const fieldset = form.querySelector("fieldset");
  const status = document.getElementById("server-editor-result");
  const help = document.getElementById("server-editor-help");
  const preview = document.getElementById("server-preview");
  const list = document.getElementById("server-preview-routes");
  const select = document.getElementById("saved-server-configurations");
  const apply = document.getElementById("apply-server-change");
  const endpoint = "/api/v1/server-configurations";
  let configurations = new Map();
  let approvedDraft;
  let registrationKey;

  function invalidate() {
    approvedDraft = undefined;
    apply.disabled = true;
    preview.hidden = true;
    status.textContent = "";
  }

  function updateMode() {
    const mode = fields.mode.value;
    for (const label of form.querySelectorAll("[data-mode]")) {
      label.hidden = !label.dataset.mode.split(" ").includes(mode);
    }
    fields.id.required = mode !== "manual";
    fields.name.required = mode === "manual";
    fields.backend_host.required = mode === "manual";
    fields.backend_port.required = mode === "manual";
    fields.primary_hostname.required = mode === "manual";
    help.textContent = {
      manual: "Leave UUID blank for a new server. The service assigns a stable identity.",
      override: "Use the Pelican UUID. Blank fields use the automatic destination or generated domain.",
      automatic: "Reset the destination, classification, domain and aliases to automatic discovery.",
      delete: "Permanently remove the manual server and its routes."
    }[mode];
    // Hidden inputs must not participate in form validation.
    for (const label of form.querySelectorAll("[data-mode]")) {
      label.querySelector("input, textarea").disabled = label.hidden;
    }
    invalidate();
  }

  function fill(id, fallbackMode) {
    const policy = configurations.get(id);
    const cfg = policy?.configuration;
    fields.id.value = id;
    fields.mode.value = cfg?.manual ? "manual" : fallbackMode;
    fields.name.value = cfg?.name || "";
    fields.linked_uuid.value = cfg?.linked_uuid || "";
    fields.backend_host.value = cfg?.backend_host || "";
    fields.backend_port.value = cfg?.backend_port || "";
    fields.allocation_id.value = cfg?.allocation_id || "";
    fields.force_minecraft.checked = !!cfg?.force_minecraft;
    fields.disabled.checked = !!(cfg?.disabled || policy?.excluded);
    fields.primary_hostname.value = policy?.primary_hostname || "";
    fields.aliases.value = policy?.aliases.join("\n") || "";
    updateMode();
  }

  open.addEventListener("click", async () => {
    dialog.showModal();
    fieldset.disabled = true;
    status.textContent = "Loading server configuration…";
    try {
      const response = await fetch(endpoint, { mode: "same-origin", referrerPolicy: "same-origin", redirect: "error" });
      if (!response.ok) throw new Error();
      const data = await response.json();
      configurations = new Map(data.configurations.map(item => [item.id, item]));
      select.replaceChildren(new Option("Choose a saved configuration", ""));
      for (const record of data.configurations) {
        select.append(new Option(record.configuration?.name || record.id, record.id));
      }
      const adopted = new URLSearchParams(location.search).get("adopt") || "";
      fill(open.dataset.id || adopted, open.dataset.id || adopted ? "override" : "manual");
      if (adopted && !configurations.has(adopted)) fields.force_minecraft.checked = true;
      select.value = open.dataset.id || "";
      fieldset.disabled = false;
    } catch {
      status.textContent = "Could not load server configurations.";
    }
  });
  if (new URLSearchParams(location.search).has("adopt")) open.click();
  document.getElementById("close-server-editor").addEventListener("click", () => dialog.close());
  select.addEventListener("change", () => fill(select.value, select.value ? "override" : "manual"));
  fields.mode.addEventListener("change", updateMode);
  fields.id.addEventListener("change", () => {
    if (configurations.has(fields.id.value.trim()) && ["manual", "override"].includes(fields.mode.value)) {
      fill(fields.id.value.trim(), fields.mode.value);
    }
  });
  form.addEventListener("input", invalidate);

  form.addEventListener("submit", async event => {
    event.preventDefault();
    const id = fields.id.value.trim();
    const mode = fields.mode.value;
    const revision = configurations.get(id)?.revision ?? 0;
    const request = { mode, revision };
    if (mode === "manual" || mode === "override") {
      Object.assign(request, {
        name: mode === "manual" ? fields.name.value.trim() : "",
        linked_uuid: mode === "manual" ? fields.linked_uuid.value.trim() : "",
        backend_host: fields.backend_host.value.trim(),
        backend_port: Number(fields.backend_port.value),
        allocation_id: mode === "override" ? Number(fields.allocation_id.value) : 0,
        primary_hostname: fields.primary_hostname.value.trim(),
        aliases: fields.aliases.value.split("\n").map(s => s.trim()).filter(Boolean),
        disabled: fields.disabled.checked,
        force_minecraft: mode === "override" && fields.force_minecraft.checked
      });
    }
    const body = JSON.stringify(request);
    const draft = JSON.stringify([id, body]);
    const previewing = event.submitter?.value !== "apply";
    if (!previewing && approvedDraft !== draft) return;
    if (!previewing && !window.confirm("Apply this server configuration and reconcile routes?")) return;

    const path = endpoint + (id ? "/" + encodeURIComponent(id) : "") + (previewing ? "/preview" : "");
    fieldset.disabled = true;
    status.textContent = previewing ? "Planning routes…" : "Applying server configuration…";
    try {
      const headers = { "Content-Type": "application/json", "X-Pelican-MC-Router-CSRF": "1" };
      if (!id && !previewing) {
        if (registrationKey) headers["Idempotency-Key"] = registrationKey;
      }
      const response = await fetch(path, {
        method: id && !previewing ? "PUT" : "POST",
        mode: "same-origin",
        referrerPolicy: "same-origin",
        redirect: "error",
        headers,
        body
      });
      const data = await response.json();
      if (!response.ok) {
        invalidate();
        status.textContent = data.error || "Could not complete the request.";
        return;
      }
      if (previewing) {
        if (!id && data.id?.startsWith("manual-")) registrationKey ??= data.id.slice(7);
        list.replaceChildren();
        for (const route of data.routes) {
          const row = document.createElement("li");
          const host = route.backend.host;
          const destination = host.includes(":") ? "[" + host + "]" : host;
          row.textContent = route.hostname + " → " + destination + ":" + route.backend.port;
          list.append(row);
        }
        if (!data.routes.length) list.append("No desired routes.");
        preview.hidden = false;
        preview.open = true;
        approvedDraft = draft;
        apply.disabled = false;
        status.textContent = data.degraded
          ? "Preview uses cached Pelican inventory. Only this independent server will change."
          : "Preview ready. Apply changes to save and reconcile.";
      } else if (data.status === "applied_with_recovery_warning" || data.degraded) {
        invalidate();
        registrationKey = undefined;
        fieldset.dataset.saved = "true";
        status.textContent = data.status === "applied_with_recovery_warning"
          ? "Server configuration applied. Route recovery data could not be saved. Reconcile from Overview."
          : "Server configuration applied using cached inventory. Pelican discovery remains degraded.";
        const link = document.createElement("a");
        link.href = "/dashboard/servers";
        link.textContent = " View saved servers";
        status.append(link);
      } else {
        location.assign(mode === "delete" || mode === "automatic" ? "/dashboard/servers" : "/dashboard/servers/" + encodeURIComponent(data.id));
      }
    } catch {
      invalidate();
      status.textContent = "Could not confirm the request. Reload and check the saved configuration.";
    } finally {
      fieldset.disabled = fieldset.dataset.saved === "true";
    }
  });
})();
