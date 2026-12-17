(() => {
  "use strict";

  const get = id => document.getElementById(id);
  const section = get("dns-connections");
  if (!section) return;
  const canConfigure = section.dataset.operator === "true";
  const form = get("dns-form");
  const accountForm = get("dns-account-form");
  const accountFeedback = get("dns-accounts-feedback");
  const accountsTable = get("dns-accounts");
  const scopes = get("dns-scope");
  const recordFeedback = get("dns-record-feedback");
  const readRecords = get("dns-read");
  const preview = get("dns-preview");
  const feedback = get("dns-feedback");
  const zones = get("dns-zones");
  const desiredTable = get("dns-records");
  const initial = form ? JSON.parse(get("dns-document").value) : {};
  const stateName = value => (value || "unavailable").replaceAll("_", " ");
  const time = value => value ? new Date(value).toLocaleString() : "—";
  let catalog = {accounts: [], scopes: [], providers: [], activity: []};
  let editingAccount, selected, liveRows = [], previewToken = "";

  async function request(path, method = "GET", body) {
    const response = await fetch("/api/v1/dns" + path, {
      mode: "same-origin", referrerPolicy: "same-origin", redirect: "error", method,
      headers: {"Content-Type":"application/json", "X-Pelican-MC-Router-CSRF":"1"},
      body: body === undefined ? undefined : JSON.stringify(body)
    });
    if (!response.ok) throw new Error((await response.json()).error);
    return response.status === 204 ? null : response.json();
  }

  async function run(fieldset, output, operation) {
    if (fieldset?.disabled) return;
    if (fieldset) fieldset.disabled = true;
    output.textContent = "Checking DNS configuration…";
    try {
      await operation();
    } catch (error) {
      output.textContent = error.message || "The DNS request could not be completed.";
    } finally {
      if (fieldset) fieldset.disabled = false;
    }
  }

  function row(parent, values) {
    const tr = parent.insertRow();
    const columns = parent.closest("table").tHead.rows[0].cells;
    for (const [index, value] of values.entries()) {
      const cell = tr.insertCell();
      cell.textContent = value;
      if (columns[index]) cell.dataset.label = columns[index].textContent;
    }
    return tr;
  }

  function button(container, label, accessibleLabel, action, disabled = false) {
    const element = document.createElement("button");
    element.type = "button";
    element.textContent = label;
    element.setAttribute("aria-label", accessibleLabel);
    element.disabled = disabled;
    element.addEventListener("click", action);
    container.append(element);
  }

  function provider(id) { return catalog.providers.find(item => item.provider === id); }
  function providerName(id) { return provider(id)?.name || id; }
  function scopeName(id) { return catalog.scopes.find(item => item.scope === id)?.zone_name || "Default domain"; }
  function savedDefault() {
    return catalog.scopes.find(item => item.scope === "default") || {...initial, scope:"default", account:"default", provider:"cloudflare", records:[]};
  }

  function pick(id) {
    return catalog.scopes.find(item => item.scope === id) || savedDefault();
  }

  function providerForForm() {
    const f = form.elements;
    const account = catalog.accounts.find(item => item.id === f.account.value);
    return selected.scope === "default" && f.account.value === "default" ? f.provider.value : account?.provider;
  }

  function ttlPolicy() {
    return provider(providerForForm())?.ttl || {minimum:60, maximum:86400, step:1, default:300};
  }

  function applyTTL(input) {
    const policy = ttlPolicy();
    input.min = policy.automatic || policy.minimum;
    input.max = policy.maximum;
    input.step = policy.automatic ? 1 : policy.step;
    const increments = policy.step > 1 ? " in increments of " + policy.step : "";
    const label = "Enter " + policy.minimum + " to " + policy.maximum + " seconds" + increments +
      (policy.automatic ? ", or " + policy.automatic + " for automatic TTL." : ".");
    input.title = label;
    const valid = input.value === "" || input.valueAsNumber === policy.automatic ||
      input.valueAsNumber >= policy.minimum && input.valueAsNumber <= policy.maximum &&
      (input.valueAsNumber - policy.minimum) % policy.step === 0;
    input.setCustomValidity(valid ? "" : label);
  }

  function describeValue(record) {
    if (!record) return "—";
    const data = record.data;
    const value = data ? data.target + ":" + data.port + " · priority " + data.priority + " · weight " + data.weight : record.content;
    return value ? value + " · TTL " + record.ttl : "—";
  }

  function resetRecords() {
    liveRows = [];
    get("dns-live").hidden = true;
    get("dns-live-records").replaceChildren();
    readRecords.disabled = !selected?.zone_id;
    const resolve = get("dns-resolve");
    if (resolve) {
      resolve.disabled = !selected?.zone_id;
      get("dns-resolve-feedback").textContent = "";
      get("dns-resolve-results").replaceChildren();
    }
    recordFeedback.textContent = readRecords.disabled
      ? "Select a configured domain to compare provider records with desired configuration."
      : "Read the provider to check ownership and synchronization.";
  }

  function renderRows() {
    const query = get("dns-search").value.toLowerCase().trim();
    const kind = get("dns-record-type").value;
    const status = get("dns-record-status").value;
    const body = get("dns-live-records");
    body.replaceChildren();
    for (const item of liveRows) {
      const destination = item.data ? item.data.target + ":" + item.data.port : (item.content || "—");
      if (kind && item.type !== kind || status && item.status !== status ||
          query && !(item.name + " " + destination).toLowerCase().includes(query)) continue;
      const tr = row(body, [item.name, item.type, destination, item.ttl ? String(item.ttl) : "—", providerName(selected.provider), item.server_id || "—", stateName(item.status)]);
      if (canConfigure) {
        const recovery = tr.insertCell();
        recovery.dataset.label = "Recovery";
        if (item.can_clear) {
          button(recovery, "Clear intent", "Clear unresolved DNS operation for " + item.name, async () => {
            if (!confirm("Clear the saved intent for " + item.name + "? Check the provider console first. The router will read the zone again before clearing local state.")) return;
            const scope = selected;
            await run(null, recordFeedback, async () => {
              await request("/recovery/clear","POST",{scope:scope.scope, name:item.name, type:item.type, revision:scope.revision});
              const result = await request("/records?scope=" + encodeURIComponent(scope.scope));
              if (scope === selected) {
                liveRows = result.records;
                renderRows();
                recordFeedback.textContent = "Unresolved DNS operation cleared.";
              }
            });
          });
        } else if (item.status === "uncertain" || item.status === "verification_pending") {
          recovery.textContent = "Inspect the provider. Remove an absent record from desired configuration, or pause the zone to retain an unchanged owned record.";
        }
      }
    }
    get("dns-live").hidden = false;
    recordFeedback.textContent = body.rows.length
      ? body.rows.length + " records from the provider and saved configuration."
      : "No records match the current filters.";
  }

  readRecords.addEventListener("click", async () => {
    const scope = selected.scope;
    readRecords.disabled = true;
    await run(null, recordFeedback, async () => {
      const result = await request("/records?scope=" + encodeURIComponent(scope));
      if (selected.scope === scope) {
        liveRows = result.records;
        renderRows();
      }
    });
    readRecords.disabled = !selected.zone_id;
  });
  for (const id of ["dns-search","dns-record-type","dns-record-status"]) {
    get(id).addEventListener("input", () => {
      if (!get("dns-live").hidden) renderRows();
    });
  }

  function resetPreview() {
    previewToken = "";
    if (!form) return;
    get("dns-save").disabled = true;
    preview.hidden = true;
  }

  function updateLegacyProvider() {
    if (!form) return;
    get("dns-legacy-secret").hidden = form.elements.provider.value !== "domeneshop";
  }

  function applyIngressControls() {
    const mode = form.elements.ingress_mode.value;
    for (const label of form.querySelectorAll("[data-ingress]")) {
      label.hidden = !label.dataset.ingress.split(" ").includes(mode);
      label.querySelector("input").disabled = label.hidden;
    }
  }

  function applyProviderControls() {
    const name = providerForForm();
    const capability = provider(name);
    const writable = capability?.writable === true;
    form.elements.enabled.disabled = !writable;
    get("dns-add").disabled = !writable;
    get("dns-legacy-credential").hidden = selected.scope !== "default" || form.elements.account.value !== "default";
    updateLegacyProvider();
    applyTTL(form.elements.ingress_ttl);
    for (const fieldset of desiredTable.children) applyTTL(fieldset.elements.ttl);
  }

  function setScope(scope) {
    selected = scope;
    scopes.value = scope.scope;
    get("dns-scope-state").textContent = "Synchronization " + stateName(scope.state) + " · Last check " + time(scope.checked_at);
    resetRecords();
    if (!form) return;
    form.dataset.revision = scope.revision || 0;
    const f = form.elements;
    f.account.value = scope.account || "default";
    if (!f.account.value && catalog.accounts.length) f.account.value = catalog.accounts[0].id;
    f.provider.value = scope.provider || "cloudflare";
    f.zone_id.value = scope.zone_id || "";
    f.zone_name.value = scope.zone_name || "";
    f.enabled.checked = scope.enabled === true;
    f.default_domain.checked = scope.default_domain === true;
    const automation = scope.automation || {};
    f.ingress_mode.value = automation.mode || "";
    f.ipv4.value = automation.ipv4 || "";
    f.ipv6.value = automation.ipv6 || "";
    f.ingress_target.value = automation.target || "";
    f.public_port.value = automation.public_port || 25565;
    f.record_limit.value = scope.record_limit || 64;
    f.ingress_ttl.value = automation.ttl ?? ttlPolicy().default;
    f.only_servers.value = (automation.only_servers || []).join(", ");
    f.excluded_servers.value = (automation.excluded_servers || []).join(", ");
    applyIngressControls();
    f.token.value = "";
    f.secret.value = "";
    zones.replaceChildren(new Option("Test the connection to list zones", ""));
    desiredTable.replaceChildren();
    for (const item of scope.records || []) addRecord(item);
    get("dns-sync").disabled = !scope.enabled || scope.state === "account_disabled";
    get("dns-delete-scope").disabled = !scope.revision || scope.scope === "default" || scope.enabled;
    applyProviderControls();
    resetPreview();
  }

  function renderCatalog() {
    accountsTable.replaceChildren();
    const hosts = get("dns-provider-hosts");
    hosts.replaceChildren();
    for (const item of catalog.providers) {
      const li = document.createElement("li");
      li.textContent = item.name + " · " + item.api_hosts.join(", ");
      hosts.append(li);
    }
    for (const item of catalog.accounts) {
      const tr = row(accountsTable, [item.label, providerName(item.provider), item.enabled ? "Enabled" : "Disabled", time(item.checked_at)]);
      if (!canConfigure) continue;
      const actions = tr.insertCell();
      actions.dataset.label = "Actions";
      button(actions, "Edit", "Edit " + item.label, () => editAccount(item));
      button(actions, "Remove", "Remove " + item.label, () => {
        if (!confirm("Remove this provider account? Assigned domains must be removed first.")) return;
        run(accountForm.querySelector("fieldset"), accountFeedback, async () => {
          await request("/accounts","DELETE",{id:item.id, revision:item.revision});
          await refresh();
          accountFeedback.textContent = "Provider account removed.";
        });
      }, item.id === "default" || catalog.scopes.some(scope => scope.account === item.id));
    }
    if (!accountsTable.rows.length) {
      const cell = row(accountsTable, ["No saved provider accounts."]).cells[0];
      cell.colSpan = canConfigure ? 5 : 4;
      delete cell.dataset.label;
    }
    const activity = get("dns-activity");
    activity.replaceChildren();
    for (const item of catalog.activity) {
      const li = document.createElement("li");
      const record = item.hostname ? item.hostname + " " + item.record_type + " · " + providerName(item.provider) + " · " +
        describeValue(item.before) + " → " + describeValue(item.after) + " · " : "";
      li.textContent = scopeName(item.scope) + " · " + record + stateName(item.outcome) + " · " + time(item.checked_at);
      activity.append(li);
    }
    if (!activity.children.length) {
      const li = document.createElement("li");
      li.textContent = "No DNS synchronization recorded.";
      activity.append(li);
    }
    scopes.replaceChildren();
    const entries = [...catalog.scopes];
    if (!entries.some(item => item.scope === "default") && canConfigure) entries.unshift(savedDefault());
    for (const scope of entries) {
      scopes.add(new Option(scope.zone_name || "Default domain", scope.scope));
    }
    if (!scopes.options.length) scopes.add(new Option("No configured domains", ""));
    if (form) {
      const f = form.elements;
      const defaultAccount = catalog.accounts.find(item => item.id === "default");
      f.account.replaceChildren(new Option(defaultAccount?.label || "Default account","default"));
      for (const item of catalog.accounts.filter(item => item.id !== "default")) f.account.add(new Option(item.label, item.id));
      f.provider.replaceChildren();
      for (const item of catalog.providers.filter(item => ["cloudflare","domeneshop"].includes(item.provider))) {
        f.provider.add(new Option(item.name, item.provider));
      }
      get("dns-new-scope").disabled = !catalog.accounts.some(item => item.enabled);
      accountForm.elements.provider.replaceChildren();
      for (const item of catalog.providers) accountForm.elements.provider.add(new Option(item.name, item.provider));
      editAccount(editingAccount, false);
    }
    setScope(pick(selected?.scope || catalog.scopes.find(item => item.default_domain)?.scope || scopes.value));
  }

  async function refresh() {
    catalog = await request("/management");
    renderCatalog();
  }

  scopes.addEventListener("change", () => setScope(pick(scopes.value)));

  function fields(f, advanced) {
    if (advanced && f.provider.value === "google-cloud-dns") {
      const raw = credentialValue(f.token).trim();
      if (raw) return {api_token:JSON.stringify(JSON.parse(raw))};
    }
    const token = credentialValue(f.token);
    const result = {api_token:token, api_secret:f.secret.closest("label").hidden ? "" : credentialValue(f.secret)};
    if (advanced) {
      for (const [input, key] of [["account","api_account"],["client_ip","api_client_ip"],["session","api_session_token"]]) {
        if (!f[input].closest("label").hidden) result[key] = credentialValue(f[input]);
      }
    }
    return result;
  }

  const credentialLabels = {
    "cloudflare":["Cloudflare API token"],
    "domeneshop":["Domeneshop API token","Domeneshop API secret"],
    "porkbun":["Porkbun API key","Porkbun secret API key"],
    "godaddy":["GoDaddy personal access token"],
    "namecheap":["Namecheap API key", "", "Namecheap username"],
    "ovhcloud":["OVHcloud application key", "OVHcloud application secret", "OVHcloud consumer key"],
    "route53":["AWS access key ID","AWS secret access key"],
    "google-cloud-dns":["Google service account key JSON"],
    "azure-dns":["Azure client ID","Azure client secret","Tenant ID / subscription ID / resource group"],
  };
  const providerLimits = {
    namecheap:"Read-only. Namecheap replaces the entire host list on write.",
    hetzner:"Read-only. This adapter does not replace or delete record sets without a conditional write.",
    desec:"Read-only. This adapter does not replace or delete record sets without a conditional write.",
    ovhcloud:"Read-only. Zone refresh can publish changes staged by another client.",
  };

  function accountFields() {
    const f = accountForm.elements;
    const name = f.provider.value;
    const capability = provider(name);
    const labels = credentialLabels[name] || [];
    for (const [key, visible, label] of [["token", true, labels[0]], ["secret", capability?.secret_required, labels[1]],
      ["account", capability?.account_required, labels[2]], ["client_ip", capability?.client_ip_required], ["session", name === "route53"]]) {
      const wrapper = accountForm.querySelector('[data-dns-field="' + key + '"]');
      wrapper.hidden = !visible;
      if (!visible) f[key].value = "";
      if (label) wrapper.querySelector("span").textContent = label;
    }
    const limit = get("dns-provider-limit");
    limit.textContent = providerLimits[name] || "";
    limit.hidden = !limit.textContent;
  }

  function editAccount(item, open = true) {
    if (!accountForm) return;
    editingAccount = item;
    const f = accountForm.elements;
    f.provider.disabled = Boolean(item);
    f.provider.value = item?.provider || catalog.providers[0]?.provider || "";
    f.label.value = item?.label || "";
    f.enabled.checked = item?.enabled ?? true;
    for (const key of ["token","secret","account","client_ip","session"]) f[key].value = "";
    const details = get("dns-account-editor");
    details.querySelector("summary").textContent = item ? "Edit provider connection" : "Add provider connection";
    if (open) {
      details.open = true;
      f.label.focus();
    }
    accountFields();
  }

  function addRecord(record = {type:"A",name:"",content:"",ttl:ttlPolicy().default}) {
    const limit = Number(form.elements.record_limit.value);
    if (!form.elements.record_limit.reportValidity() || desiredTable.children.length >= limit) {
      if (desiredTable.children.length >= limit) feedback.textContent = "Increase the record limit or remove a desired record before adding another.";
      return;
    }
    const fieldset = get("dns-row-template").content.firstElementChild.cloneNode(true);
    const values = {...record, ...record.data, content:record.data?.target ?? record.content};
    for (const input of fieldset.querySelectorAll("input, select")) {
      if (values[input.name] != null) input.value = values[input.name];
    }
    function toggle() {
      for (const label of fieldset.querySelectorAll("[data-srv]")) {
        label.hidden = fieldset.elements.type.value !== "SRV";
        label.querySelector("input").disabled = label.hidden;
      }
    }
    fieldset.elements.type.addEventListener("change", toggle);
    fieldset.querySelector("[data-dns-remove]").addEventListener("click", () => {
      fieldset.remove();
      resetPreview();
      get("dns-add").focus();
    });
    toggle();
    applyTTL(fieldset.elements.ttl);
    fieldset.elements.ttl.addEventListener("input", () => applyTTL(fieldset.elements.ttl));
    desiredTable.append(fieldset);
    return fieldset;
  }

  if (form) {
    const f = form.elements;
    const main = form.querySelector("fieldset");
    const accountMain = accountForm.querySelector("fieldset");
    applyIngressControls();
    accountForm.elements.provider.addEventListener("change", accountFields);
    get("dns-account-reset").addEventListener("click", () => editAccount(undefined));
    get("dns-account-test").addEventListener("click", () => run(accountMain, accountFeedback, async () => {
      const a = accountForm.elements;
      const result = await request("/test","POST",{...fields(a,true), provider:a.provider.value, account:editingAccount?.id || ""});
      accountFeedback.textContent = providerName(a.provider.value) + " connection succeeded. " + result.zones.length + " zones found.";
    }));
    accountForm.addEventListener("submit", event => {
      event.preventDefault();
      run(accountMain, accountFeedback, async () => {
        const a = accountForm.elements;
        await request("/accounts","PUT",{...fields(a,true),id:editingAccount?.id || "",revision:editingAccount?.revision || 0,
          provider:a.provider.value, label:a.label.value,enabled:a.enabled.checked});
        editingAccount = undefined;
        await refresh();
        get("dns-account-editor").open = false;
        accountFeedback.textContent = "Provider account saved.";
      });
    });
    get("dns-new-scope").addEventListener("click", () => {
      const account = catalog.accounts.find(item => item.enabled);
      if (!account) return;
      const scope = {scope:crypto.randomUUID(), account:account.id, provider:account.provider, records:[], enabled:false};
      scopes.add(new Option("New domain", scope.scope));
      setScope(scope);
      f.account.focus();
    });
    get("dns-delete-scope").addEventListener("click", () => {
      if (!confirm("Remove this zone authorization? Any tracked ownership must be cleaned up first.")) return;
      run(main, feedback, async () => {
        await request("/scopes","DELETE",{id:selected.scope, revision:selected.revision});
        selected = savedDefault();
        await refresh();
        feedback.textContent = "Domain removed.";
      });
    });
    function scopeCredentials() {
      return selected.scope === "default" && f.account.value === "default" ? fields(f,false) : {};
    }
    function payload() {
      const ids = value => value.split(",").map(id => id.trim()).filter(Boolean);
      const mode = f.ingress_mode.value;
      return {
        default_domain:f.default_domain.checked, record_limit:Number(f.record_limit.value),
        automation:mode ? {mode,ipv4:mode === "static" ? f.ipv4.value : "", ipv6:mode === "static" ? f.ipv6.value : "",
          target:f.ingress_target.value.trim(), ttl:Number(f.ingress_ttl.value),public_port:Number(f.public_port.value),
          only_servers:ids(f.only_servers.value), excluded_servers:ids(f.excluded_servers.value)} : undefined,
        ...scopeCredentials(), scope:selected.scope, account:f.account.value, provider:providerForForm(),
        enabled:f.enabled.checked, zone_id:f.zone_id.value.trim(), zone_name:f.zone_name.value.trim(),
        revision:Number(form.dataset.revision), preview_token:previewToken,
        records:[...desiredTable.children].map(fieldset => {
          const inputs = fieldset.elements;
          const type = inputs.type.value;
          const record = {type, name:inputs.name.value, ttl:Number(inputs.ttl.value)};
          if (type === "SRV") {
            record.data = {target:inputs.content.value, port:Number(inputs.port.value), priority:Number(inputs.priority.value), weight:Number(inputs.weight.value)};
          } else {
            record.content = inputs.content.value;
          }
          return record;
        })
      };
    }
    form.addEventListener("input", resetPreview);
    f.ingress_mode.addEventListener("change", applyIngressControls);
    f.ingress_ttl.addEventListener("input", () => applyTTL(f.ingress_ttl));
    get("dns-resolve").addEventListener("click", async event => {
      const scope = selected;
      const control = event.currentTarget;
      const output = get("dns-resolve-feedback");
      const list = get("dns-resolve-results");
      control.disabled = true;
      list.replaceChildren();
      await run(null, output, async () => {
        const data = await request("/resolve?scope=" + encodeURIComponent(scope.scope), "POST");
        if (scope !== selected) return;
        for (const item of data.results) {
          const li = document.createElement("li");
          li.textContent = item.name + " " + item.type + " · " + stateName(item.state);
          list.append(li);
        }
        output.textContent = data.results.length ? "Resolver check complete." : "No saved desired records to check.";
      });
      control.disabled = !selected.zone_id;
    });
    for (const input of [f.account, f.provider]) input.addEventListener("change", () => {
      f.token.value = f.secret.value = "";
      f.zone_id.value = f.zone_name.value = "";
      zones.replaceChildren(new Option("Test the connection to list zones", ""));
      if (!provider(providerForForm())?.writable) f.enabled.checked = false;
      if (!selected.automation) f.ingress_ttl.value = ttlPolicy().default;
      applyProviderControls();
    });
    zones.addEventListener("change", () => {
      if (!zones.value) return;
      f.zone_id.value = zones.value;
      f.zone_name.value = zones.selectedOptions[0].textContent;
      resetPreview();
    });
    get("dns-add").addEventListener("click", () => {
      resetPreview();
      addRecord()?.elements.name.focus();
    });
    get("dns-test").addEventListener("click", () => run(main, feedback, async () => {
      const name = providerForForm();
      const data = await request("/test","POST",{...scopeCredentials(), account:f.account.value, provider:name, zone_id:f.zone_id.value.trim()});
      zones.replaceChildren(new Option("Select a zone", ""));
      for (const zone of data.zones) zones.add(new Option(zone.name,zone.id));
      feedback.textContent = providerName(name) + " connection succeeded.";
    }));
    form.addEventListener("submit", event => {
      event.preventDefault();
      resetPreview();
      run(main, feedback, async () => {
        const data = await request("/preview","POST",payload());
        previewToken = data.preview_token;
        get("dns-save").disabled = data.conflict && f.enabled.checked;
        preview.replaceChildren();
        for (const op of data.operations) {
          const li = document.createElement("li");
          const desired = ["delete","forget"].includes(op.action) ? null : op.record;
          li.textContent = op.action + " " + op.record.type + " " + op.record.name +
            " · " + describeValue(op.current) + " → " + describeValue(desired);
          preview.append(li);
        }
        if (!data.operations.length) {
          const li = document.createElement("li");
          li.textContent = "No DNS record operations in this preview.";
          preview.append(li);
        }
        preview.hidden = false;
        feedback.textContent = data.conflict ? "Review the conflicting records." : "Preview ready for review.";
      });
    });
    get("dns-save").addEventListener("click", () => {
      if (!previewToken || !form.reportValidity() || !confirm("Save the reviewed DNS configuration? Enabled synchronization may change owned records.")) return;
      run(main, feedback, async () => {
        await request("","PUT",payload());
        await refresh();
        feedback.textContent = "DNS configuration saved.";
      });
    });
    get("dns-sync").addEventListener("click", () => {
      if (!confirm("Synchronize the saved DNS configuration now?")) return;
      run(main, feedback, async () => {
        const result = await request("/reconcile?scope=" + encodeURIComponent(selected.scope),"POST");
        await refresh();
        feedback.textContent = result?.state === "verification_pending" ? "The provider accepted DNS changes. Verification is pending." : "DNS synchronization completed.";
      });
    });
  }
  refresh().catch(error => {
    accountFeedback.textContent = error.message || "DNS settings are unavailable.";
  });
})();
