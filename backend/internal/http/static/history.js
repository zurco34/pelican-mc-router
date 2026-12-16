(() => {
  "use strict";
  const server = document.getElementById("history-server");
  if (!server) return;
  const range = document.getElementById("history-range");
  const feedback = document.getElementById("history-feedback");
  const graph = document.getElementById("history-graphs");
  const table = document.getElementById("history-table");
  const summary = document.getElementById("history-summary");
  let request;
  let shown;

  const metrics = {
    players: ["Players", ""],
    availability_percent: ["Availability", "%"],
    latency_ms: ["Latency", " ms"],
    outage_seconds: ["Observed outage", " s"],
    routing_failures: ["Routing failures", ""],
    discovery_failures: ["Discovery failures", ""]
  };
  function display(value, key) {
    return value == null ? "—" : Number(value).toLocaleString(undefined, {maximumFractionDigits: 1}) + metrics[key][1];
  }
  function draw(canvas, values, key) {
    const width = 512, height = 165, margin = 26;
    const context = canvas.getContext("2d");
    const colors = getComputedStyle(canvas);
    const highest = Math.max(1, ...values.filter(value => value != null));
    const max = key === "availability_percent" ? 100 : highest;
    context.clearRect(0, 0, width, height);
    context.font = "12px sans-serif";
    context.fillStyle = colors.color;
    context.fillText(display(max, key), 1, 13);
    context.fillText("0", 1, height - 2);
    context.strokeStyle = colors.color;
    context.beginPath();
    context.moveTo(margin, 18);
    context.lineTo(margin, height - 16);
    context.lineTo(width - 8, height - 16);
    context.stroke();
    context.lineWidth = 2;
    let previous;
    for (const [index, value] of values.entries()) {
      if (value == null) { previous = undefined; continue; }
      const x = margin + index * (width - margin - 8) / Math.max(1, values.length - 1);
      const y = height - 16 - value / max * (height - 34);
      if (previous) {
        context.beginPath();
        context.moveTo(previous.x, previous.y);
        context.lineTo(x, y);
        context.stroke();
      }
      context.fillRect(x - 1, y - 1, 3, 3);
      previous = {x,y};
    }
  }
  function render(report, perServer) {
    const keys = perServer ? Object.keys(metrics).slice(0, 5) : Object.keys(metrics).slice(4);
    graph.replaceChildren();
    for (const key of keys) {
      const figure = document.createElement("figure");
      figure.className = "history-chart";
      const caption = document.createElement("figcaption");
      caption.textContent = metrics[key][0];
      const canvas = document.createElement("canvas");
      canvas.width = 512;
      canvas.height = 165;
      canvas.setAttribute("aria-hidden", "true");
      figure.append(caption, canvas);
      graph.append(figure);
      draw(canvas, report.points.map(point => key === "outage_seconds" && point.offline === 0 && point.online === 0 ? null : point[key]), key);
    }
    const body = table.querySelector("tbody");
    body.replaceChildren();
    for (const point of report.points) {
      if (!point.online && !point.offline && !point.unknown && !point.routing_failures && !point.discovery_failures) continue;
      const row = body.insertRow();
      row.insertCell().textContent = new Date(point.from).toISOString().slice(0, 16).replace("T", " ");
      for (const key of Object.keys(metrics)) row.insertCell().textContent = display(point[key], key);
    }
    table.hidden = body.rows.length === 0;
    summary.hidden = !perServer;
    document.getElementById("history-success").textContent = report.last_success ? new Date(report.last_success).toLocaleString() : "Never";
    document.getElementById("history-failure").textContent = report.last_failure ? new Date(report.last_failure).toLocaleString() : "Never";
    document.getElementById("history-uptime").textContent = report.uptime_seconds == null ? "Unavailable" : display(report.uptime_seconds, "outage_seconds");
    feedback.textContent = table.hidden ? "No observations in this time range." : "History retained for up to " + report.retention_days + " days. Gaps indicate missing observations.";
  }
  async function load() {
    request?.abort();
    const current = new AbortController();
    request = current;
    const selection = server.value;
    const query = new URLSearchParams({range: range.value, server_id: selection});
    feedback.textContent = "Loading monitoring history…";
    try {
      const response = await fetch("/api/v1/monitoring/history?" + query, {signal: current.signal, mode: "same-origin", redirect: "error"});
      if (!response.ok) throw new Error();
      const report = await response.json();
      if (current.signal.aborted) return;
      shown = {report, perServer: selection !== ""};
      render(shown.report, shown.perServer);
    } catch {
      if (current.signal.aborted) return;
      shown = undefined;
      graph.replaceChildren();
      table.hidden = true;
      summary.hidden = true;
      feedback.textContent = "Monitoring history is unavailable. Try another server or reload.";
    }
  }
  server.addEventListener("change", load);
  range.addEventListener("change", load);
  new MutationObserver(() => {
    if (shown) render(shown.report, shown.perServer);
  }).observe(document.documentElement, {attributes:true, attributeFilter:["data-theme"]});
  load();
})();
