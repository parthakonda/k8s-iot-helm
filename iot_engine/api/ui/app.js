"use strict";
// The dashboard: reads /-/status every few seconds and draws it. Everything
// from the agent is put on the page as text, never as markup.

const login = document.getElementById("login");
const content = document.getElementById("content");
const summary = document.getElementById("summary");
const signout = document.getElementById("signout");
const loginError = document.getElementById("login-error");
let token = sessionStorage.getItem("iot-admin-token") || "";
let timer = null;

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined && text !== null) node.textContent = String(text);
  if (className) node.className = className;
  return node;
}

function table(headers, rows) {
  const wrap = element("div", null, "scroll");
  const grid = element("table");
  const head = element("tr");
  headers.forEach((title) => head.append(element("th", title)));
  grid.append(head);
  rows.forEach((cells) => {
    const row = element("tr");
    cells.forEach((cell) => {
      const td = element("td");
      if (cell instanceof Node) td.append(cell);
      else { td.textContent = cell === undefined || cell === null ? "" : String(cell); if (typeof cell === "number") td.className = "number"; }
      row.append(td);
    });
    grid.append(row);
  });
  wrap.append(grid);
  return wrap;
}

function pill(text, kind) { return element("span", text, "pill " + kind); }

function ago(stamp) {
  if (!stamp || stamp.startsWith("0001")) return "never";
  const seconds = Math.max(0, Math.round((Date.now() - new Date(stamp).getTime()) / 1000));
  if (seconds < 60) return seconds + " s ago";
  if (seconds < 3600) return Math.round(seconds / 60) + " min ago";
  return Math.round(seconds / 3600) + " h ago";
}

function count(number, one, many) { return number + " " + (number === 1 ? one : many); }

function duration(seconds) {
  if (seconds < 60) return seconds + " s";
  if (seconds < 3600) return Math.round(seconds / 60) + " min";
  if (seconds < 172800) return Math.round(seconds / 3600) + " h";
  return Math.round(seconds / 86400) + " days";
}

async function call(path, method) {
  const response = await fetch(path, { method: method || "GET", headers: { Authorization: "Bearer " + token } });
  if (response.status === 401) throw new Error("unauthorized");
  return response.json();
}

function drawTenant(tenant) {
  const box = element("section");
  const title = element("h2", tenant.displayName ? tenant.displayName + " (" + tenant.name + ")" : tenant.name);
  box.append(title);
  const line = element("p", null, "muted");
  line.append(tenant.healthy ? pill("loaded", "good") : pill("not loaded", "bad"), " ",
    count(tenant.routes.length, "route", "routes") + ", " + (tenant.public ? "no API key needed" : "API key required") + ", loaded " + ago(tenant.loadedAt));
  box.append(line);
  if (tenant.reloadError) box.append(element("p", "Last reload failed: " + tenant.reloadError, "bad"));

  box.append(element("h3", "Devices"));
  box.append(tenant.devices.length === 0 ? element("p", "None.", "muted") : table(
    ["Device", "Protocol", "Address", "State", "Calls", "Errors", "Last call", "Last error"],
    tenant.devices.map((device) => [
      device.name, device.protocol, device.address,
      pill(device.state, device.state === "up" ? "good" : device.state === "down" ? "bad" : "muted"),
      device.calls, device.errors,
      device.calls ? (device.lastLatencySeconds < 0.001 ? "under 1 ms" : Math.round(device.lastLatencySeconds * 1000) + " ms") : "",
      device.state === "down" ? device.lastError : "",
    ])));

  if (tenant.jobs.length > 0) {
    box.append(element("h3", "Jobs"));
    box.append(table(["Job", "Trigger", "Runs", "Failures", "Dropped", "Last run", "Last error"],
      tenant.jobs.map((job) => [job.name, job.trigger, job.runs, job.failures, job.dropped, ago(job.lastRun), job.lastError || ""])));
  }

  if (tenant.simulators.length > 0) {
    box.append(element("h3", "Simulators"));
    box.append(table(["Simulator", "Protocol", "Address", "State", ""],
      tenant.simulators.map((simulator) => {
        const button = element("button", simulator.running ? "Stop" : "Start");
        button.addEventListener("click", async () => {
          button.disabled = true;
          await call("/-/tenants/" + encodeURIComponent(tenant.name) + "/simulators/" + encodeURIComponent(simulator.name) + "/" + (simulator.running ? "stop" : "start"), "POST").catch(() => {});
          refresh();
        });
        return [simulator.name, simulator.protocol, simulator.address || "",
          pill(simulator.running ? "running" : "stopped", simulator.running ? "good" : "muted"), button];
      })));
  }

  const codes = Object.keys(tenant.requests).sort();
  if (codes.length > 0) {
    box.append(element("h3", "Requests answered"));
    box.append(table(codes.map((code) => "HTTP " + code), [codes.map((code) => tenant.requests[code])]));
  }
  return box;
}

function draw(status) {
  const down = status.tenants.reduce((count, tenant) => count + tenant.devices.filter((device) => device.state === "down").length, 0);
  summary.textContent = "Up " + duration(status.uptimeSeconds) + " · " + count(status.tenants.length, "tenant", "tenants") + " · " +
    (down === 0 ? "no devices down" : count(down, "device", "devices") + " down");
  summary.className = down === 0 ? "muted" : "bad";

  const nodes = [];
  const drivers = element("section");
  drivers.append(element("h2", "Drivers"));
  const builtIn = status.protocols.filter((protocol) => !status.plugins.some((plugin) => plugin.protocol === protocol));
  drivers.append(element("p", "Built in: " + builtIn.join(", "), "muted"));
  if (status.plugins.length > 0) {
    drivers.append(table(["Plugin", "Version", "Protocol", "Kinds", "State"], status.plugins.map((plugin) => [
      plugin.name, plugin.version, plugin.protocol, plugin.kinds.join(", "),
      pill(plugin.running ? "running" : "stopped", plugin.running ? "good" : "warn")])));
  }
  nodes.push(drivers);
  status.tenants.forEach((tenant) => nodes.push(drawTenant(tenant)));
  content.replaceChildren(...nodes);
}

async function refresh() {
  try {
    draw(await call("/-/status"));
    loginError.textContent = "";
    login.hidden = true; content.hidden = false; signout.hidden = false;
  } catch (problem) {
    if (problem.message === "unauthorized") {
      stop();
      loginError.textContent = token ? "That token was not accepted." : "";
      token = ""; sessionStorage.removeItem("iot-admin-token");
    } else {
      summary.textContent = "The agent is not answering."; summary.className = "bad";
    }
  }
}

function start() { refresh(); clearInterval(timer); timer = setInterval(refresh, 5000); }
function stop() { clearInterval(timer); login.hidden = false; content.hidden = true; signout.hidden = true; summary.textContent = "Not connected"; summary.className = "muted"; }

login.addEventListener("submit", (event) => {
  event.preventDefault();
  token = document.getElementById("token").value.trim();
  sessionStorage.setItem("iot-admin-token", token);
  document.getElementById("token").value = "";
  start();
});
signout.addEventListener("click", () => { token = ""; sessionStorage.removeItem("iot-admin-token"); stop(); });
if (token) start();
