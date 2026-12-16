(() => {
  "use strict";
  const form = document.getElementById("dns-form");
  if (!form) return;
  const main = form.querySelector("fieldset");
  const status = document.getElementById("dns-feedback");
  const records = document.getElementById("dns-records");
  const preview = document.getElementById("dns-preview");
  const save = document.getElementById("dns-save");
  const zones = document.getElementById("dns-zones");
  const add = document.getElementById("dns-add");
  const template = document.getElementById("dns-row-template");
  let token = "";
  function invalidate() {
    token = "";
    save.disabled = true;
    preview.hidden = true;
  }
  function addRecord(record = {type:"A",name:"",content:"",ttl:300}) {
    if (records.children.length >= 64) return;
    const fields = template.content.firstElementChild.cloneNode(true);
    const values = {...record, ...record.data, content: record.data?.target ?? record.content};
    for (const input of fields.querySelectorAll("input, select")) {
      if (values[input.name] != null) input.value = values[input.name];
    }
    function toggle() {
      const srv = fields.elements.type.value === "SRV";
      for (const label of fields.querySelectorAll("[data-srv]")) {
        label.hidden = !srv;
        label.querySelector("input").disabled = !srv;
      }
    }
    fields.elements.type.addEventListener("change", toggle);
    fields.querySelector("[data-dns-remove]").addEventListener("click", () => {
      fields.remove();
      invalidate();
      add.focus();
    });
    toggle();
    records.append(fields);
    return fields;
  }
  for (const r of JSON.parse(document.getElementById("dns-document").value)) addRecord(r);
  add.addEventListener("click", () => {
    invalidate();
    addRecord()?.elements.name.focus();
  });
  form.addEventListener("input", invalidate);
  zones.addEventListener("change", () => {
    if (!zones.value) return;
    form.elements.zone_id.value = zones.value;
    form.elements.zone_name.value = zones.selectedOptions[0].textContent;
    invalidate();
  });
  function payload() {
    return {
      enabled:form.elements.enabled.checked, zone_id:form.elements.zone_id.value.trim(),
      zone_name:form.elements.zone_name.value.trim(), api_token:form.elements.token.value,
      revision:Number(form.dataset.revision), preview_token:token,
      records:[...records.children].map(row => {
        const f = row.elements;
        const type = f.type.value;
        const record = {type, name:f.name.value, ttl:Number(f.ttl.value)};
        if (type === "SRV") {
          record.data = {target:f.content.value, port:Number(f.port.value), priority:Number(f.priority.value), weight:Number(f.weight.value)};
        } else {
          record.content = f.content.value;
        }
        return record;
      })
    };
  }
  async function run(path, method, data, result) {
    if (form.elements.token.value && !isSecureContext) {
      status.textContent = "Use HTTPS or loopback to enter a provider token.";
      return;
    }
    main.disabled = true;
    status.textContent = "Checking DNS configuration…";
    try {
      const response = await fetch("/api/v1/dns" + path, {
        mode:"same-origin", redirect:"error", method,
        headers:{"Content-Type":"application/json","X-Pelican-MC-Router-CSRF":"1"},
        body:data === undefined ? undefined : JSON.stringify(data)
      });
      if (!response.ok) throw new Error((await response.json()).error);
      result(response.status === 204 ? null : await response.json());
    } catch (error) {
      invalidate();
      status.textContent = error.message || "The DNS request could not be completed.";
    } finally {
      main.disabled = false;
    }
  }
  document.getElementById("dns-test").addEventListener("click", () => {
    run("/test","POST",{api_token:form.elements.token.value, zone_id:form.elements.zone_id.value.trim()}, data => {
      zones.replaceChildren(new Option("Select a zone", ""));
      for (const zone of data.zones) zones.add(new Option(zone.name,zone.id));
      status.textContent = "Cloudflare connection succeeded.";
    });
  });
  form.addEventListener("submit", event => {
    event.preventDefault();
    run("/preview","POST",payload(), data => {
      token = data.preview_token;
      save.disabled = data.conflict && form.elements.enabled.checked;
      preview.replaceChildren();
      for (const op of data.operations) {
        const li = document.createElement("li");
        li.textContent = op.action + " " + op.record.type + " " + op.record.name;
        preview.append(li);
      }
      if (!data.operations.length) {
        const li = document.createElement("li");
        li.textContent = "No DNS record operations in this preview.";
        preview.append(li);
      }
      preview.hidden = false;
      status.textContent = data.conflict ? "Review the conflicting records." : "Preview ready for review.";
    });
  });
  save.addEventListener("click", () => {
    if (!token || !form.reportValidity() || !confirm("Save the reviewed DNS configuration? Enabled synchronization may change owned records.")) return;
    run("","PUT",payload(), () => {
      form.elements.token.value = "";
      location.reload();
    });
  });
  document.getElementById("dns-sync").addEventListener("click", () => {
    if (!confirm("Synchronize the saved DNS configuration now?")) return;
    run("/reconcile","POST",undefined, () => location.reload());
  });
})();
