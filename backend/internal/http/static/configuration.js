(() => {
 "use strict";
 const filter = document.getElementById("activity-filter");
 if (filter) filter.addEventListener("change", () => {for (const section of document.querySelectorAll("[data-activity]")) section.hidden = filter.value !== "all" && section.dataset.activity !== filter.value;});
 const form = document.getElementById("configuration-form");
 if (!form) return;
 const setup = form.dataset.setup === "true";
 const connection = form.dataset.connection === "true";
 const base = setup ? "/api/v1/browser-setup" : "/api/v1/configuration";
 const feedback = document.getElementById("configuration-feedback");
 const apply = document.getElementById("apply-configuration");
 let documentValue = setup ? null : JSON.parse(document.getElementById("configuration-document").value);
 let token = "", busy = false;
 const invalidate = () => {token = ""; apply.disabled = true; document.getElementById("configuration-preview").hidden = true;};
 form.addEventListener("input", invalidate);
 if (setup) form.addEventListener("submit", event => {
  if (!document.getElementById("setup-next").hidden) {
   event.preventDefault();
   event.stopImmediatePropagation();
   document.getElementById("setup-next").click();
  }
 });
 const headers = () => {
  const value = {"Content-Type":"application/json","X-Pelican-MC-Router-CSRF":"1"};
  if (setup) {
   if (!secureCredentialContext) throw new Error("Open setup over HTTPS or from a loopback address.");
   value.Authorization = "Bearer " + credentialValue(form.elements.bootstrap_token);
  }
  return value;
 };
 async function request(path, method, body) {
  const response = await fetch(path, {method,headers:headers(),mode:"same-origin", referrerPolicy:"same-origin",redirect:"error",body:body === undefined ? undefined : JSON.stringify(body)});
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "Request failed. Reload to inspect the current state.");
  return data;
 }
 async function ensureDocument() {
  if (!documentValue) {const snapshot = await request(base,"GET");documentValue = snapshot.configuration;form.dataset.revision = snapshot.revision;}
 }
 function fillFields() {
  form.elements.panel_url.value = documentValue.panel_url;
  form.elements.router_domain.value = documentValue.router_domain;
  if (!setup && !connection) {
   const o = documentValue.options, m = o.monitoring;
   form.elements.discovery_interval.value = o.discovery_interval_seconds;
   form.elements.monitor_interval.value = m.interval_seconds;
   form.elements.monitor_timeout.value = m.timeout_ms;
   form.elements.monitor_workers.value = m.concurrency;
   form.elements.public_port.value = m.public_port;
   form.elements.expected_proxy_ips.value = m.expected_proxy_ips.join(", ");
  }
 }
 async function candidate() {
  await ensureDocument();
  const value = structuredClone(documentValue);
  value.panel_url = form.elements.panel_url.value.trim();value.router_domain = form.elements.router_domain.value.trim();
  if (!setup && !connection) {
   value.options.discovery_interval_seconds = Number(form.elements.discovery_interval.value);
   value.options.monitoring = {...value.options.monitoring,interval_seconds:Number(form.elements.monitor_interval.value),timeout_ms:Number(form.elements.monitor_timeout.value),concurrency:Number(form.elements.monitor_workers.value),public_port:Number(form.elements.public_port.value),expected_proxy_ips:form.elements.expected_proxy_ips.value.split(",").map(v => v.trim()).filter(Boolean)};
  }
  const key = credentialValue(form.elements.pelican_api_key);
  return {revision: form.dataset.revision, configuration: value,
    pelican_secret_name: form.elements.secret_name.value.trim(),
    pelican_api_key: key || undefined, preview_token: token};
 }
 async function work(task) {
  if (busy) return;
  busy = true;form.querySelector("fieldset").disabled = true;
  try {await task();} catch (error) {feedback.textContent = error.message || "Could not confirm the request. Reload to inspect the applied state.";invalidate();}
  finally {busy = false;form.querySelector("fieldset").disabled = false;apply.disabled = !token;}
 }
 document.getElementById("test-panel").addEventListener("click", () => work(async () => {feedback.textContent = "Testing the approved Pelican endpoint…";await request(base + "/test-panel","POST",await candidate());feedback.textContent = "Pelican connection succeeded.";}));
 document.getElementById("test-backend").addEventListener("click", () => work(async () => {feedback.textContent = "Reading configured backend…";const data = await request(base + "/test-backend","POST");feedback.textContent = "Backend configuration is readable (" + data.source.replaceAll("_"," ") + "). Proxy connectivity remains unverified.";}));
 form.addEventListener("submit", event => {event.preventDefault();work(async () => {
  feedback.textContent = "Validating configuration and route ownership…";
  const result = await request(base + "/preview","POST",await candidate());token = result.preview_token;
  const rows = document.getElementById("configuration-preview-rows");rows.replaceChildren();
  for (const route of result.routes) {const row = document.createElement("tr");for (const text of [route.hostname,route.server_id,route.backend.host + ":" + route.backend.port]) {const cell = document.createElement("td");cell.textContent = text;row.append(cell);}rows.append(row);}
  document.getElementById("configuration-summary").textContent = result.route_count + " desired routes. " + result.routes_omitted + " additional routes omitted from this display. Preview has made no changes.";
  document.getElementById("configuration-preview").hidden = false;feedback.textContent = "Preview ready. Review destinations and confirm application.";
 });});
 apply.addEventListener("click", () => {if (!token || !confirm("Apply this complete configuration? Managed routes may be added, changed or removed.")) return;work(async () => {
  feedback.textContent = "Pending: reconciling and committing configuration…";
  const state = document.getElementById("configuration-state");if (state) state.textContent = "pending";
  const result = await request(base, setup ? "POST" : "PUT", await candidate());invalidate();
  feedback.textContent = result.recovery_snapshot ? "Configuration applied." : "Configuration applied. Recovery snapshot needs a successful reconciliation.";
  form.elements.secret_name.value = "";
  if (form.elements.pelican_api_key) form.elements.pelican_api_key.value = "";
  if (setup) {form.elements.bootstrap_token.value = "";form.hidden = true;document.getElementById("setup-success").hidden = false;}
  else {const snapshot = await request(base,"GET");documentValue = snapshot.configuration;form.dataset.revision = snapshot.revision;fillFields();if (state) state.textContent = snapshot.status;}
 });});
 const input = document.getElementById("configuration-import");
 if (setup) {
  const steps = [...form.querySelectorAll("[data-setup-step]")];
  const next = document.getElementById("setup-next");
  const back = document.getElementById("setup-back");
  let index = 0;
  function showStep() {
   steps.forEach((step, i) => { step.hidden = i !== index; });
   document.getElementById("setup-progress").textContent = "Step " + (index + 1) + " of " + steps.length;
   back.hidden = index === 0;
   next.hidden = index === steps.length - 1;
   steps[index].querySelector("h3").focus();
  }
  next.addEventListener("click", () => {
   for (const field of steps[index].querySelectorAll("input")) {
    if (!field.reportValidity()) return;
   }
   work(async () => {
   if (index === 0) await ensureDocument();
   if (index === 2) {
    await request(base + "/test-panel", "POST", await candidate());
    feedback.textContent = "Pelican connection and permissions verified.";
   } else {
    feedback.textContent = "";
   }
   index++;
   showStep();
   });
  });
  back.addEventListener("click", () => {
   index--;
   invalidate();
   showStep();
  });
 }
 if (input) input.addEventListener("change", () => work(async () => {
  invalidate();const file = input.files[0];if (!file) return;if (file.size > 3 * 1024 * 1024) throw new Error("Configuration exceeds the 3 MiB import limit.");
  const value = JSON.parse(await file.text());if (value.schema_version !== 1 || !value.options?.monitoring || !Array.isArray(value.servers) || !value.discovery) throw new Error("Invalid configuration format.");
  documentValue = value;fillFields();feedback.textContent = "Import loaded for review. Preview and confirmation are required before application.";
 }));
})();
