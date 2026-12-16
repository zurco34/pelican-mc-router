(() => {
  "use strict";
  for (const form of document.querySelectorAll(".notification-form")) {
    const fields = form.elements;
    const group = form.querySelector("fieldset");
    const status = form.querySelector('[role="status"]');
    const test = form.querySelector("[data-notification-test]");
    const endpoint = "/api/v1/notifications/" + form.dataset.channel;
    async function request(path, method, body) {
      group.disabled = true;
      try {
        const response = await fetch(path, {
          method, mode: "same-origin", redirect: "error",
          headers: {"Content-Type":"application/json","X-Pelican-MC-Router-CSRF":"1"},
          body: body ? JSON.stringify(body) : undefined
        });
        if (!response.ok) throw new Error((await response.json()).error);
        return response.status === 204 ? null : await response.json();
      } finally {
        group.disabled = false;
      }
    }
    form.addEventListener("submit", async event => {
      event.preventDefault();
      if (fields.endpoint.value && !isSecureContext) {
        status.textContent = "Use HTTPS or loopback to enter a webhook URL.";
        return;
      }
      status.textContent = "Saving notification configuration…";
      try {
        const result = await request(endpoint, "PUT", {
          revision: Number(form.dataset.revision),
          endpoint: fields.endpoint.value.trim(),
          enabled: fields.enabled.checked,
          delay_seconds: Number(fields.delay.value),
          cooldown_seconds: Number(fields.cooldown.value),
          events: Array.from(form.querySelectorAll('input[name="event"]:checked'), check => check.value)
        });
        fields.endpoint.value = "";
        form.dataset.revision = result.revision;
        test.disabled = !result.credential_configured;
        status.textContent = "Saved.";
      } catch (error) {
        status.textContent = error.message || "Could not save notification settings.";
      }
    });
    test.addEventListener("click", async () => {
      status.textContent = "Sending test notification…";
      try {
        await request(endpoint + "/test", "POST");
        status.textContent = "Test delivered. Reload to see delivery history.";
      } catch (error) {
        status.textContent = error.message || "Test delivery failed.";
      }
    });
  }
})();
