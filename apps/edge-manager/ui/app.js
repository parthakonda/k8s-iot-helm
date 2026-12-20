"use strict";
// One page over many agents. Everything from the agents is put on the page
// as text, never as markup.

const login = document.getElementById("login");
const content = document.getElementById("content");
const summary = document.getElementById("summary");
const signout = document.getElementById("signout");
const loginError = document.getElementById("login-error");
let token = sessionStorage.getItem("edge-manager-token") || "";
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
      if (cell instanceof Node) td.append(cell); else td.textContent = cell === undefined || cell === null ? "" : String(cell);
      row.append(td);
    });
    grid.append(row);
  });
  wrap.append(grid);
  return wrap;
}

function pill(text, kind) { return element("span", text, "pill " + kind); }

async function call(path, method) {
  const response = await fetch(path, { method: method || "GET", headers: { Authorization: "Bearer " + token } });
  if (response.status === 401) throw new Error("unauthorized");
  return response.json();
}

function drawAgent(agent) {
  const box = element("section");
  box.append(element("h2", agent.name));
  const line = element("p", null, "muted");
  if (!agent.reachable) {
    line.append(pill("unreachable", "bad"), " " + agent.url + " - " + (agent.error || ""));
    box.append(line);
    return box;
  }
  const counts = agent.summary;
  const trouble = counts.devicesDown + counts.jobsFailing + counts.unhealthyTenants + counts.pluginsDown;
  line.append(trouble === 0 ? pill("all well", "good") : pill("needs attention", "warn"), " " + agent.url);
  box.append(line);
  box.append(table(["Tenants", "Not loaded", "Devices", "Down", "Jobs", "Failing", "Plugins stopped"],
    [[counts.tenants, counts.unhealthyTenants, counts.devices, counts.devicesDown, counts.jobs, counts.jobsFailing, counts.pluginsDown]]));

  const details = element("details");
  details.append(element("summary", "Tenants and devices"));
  (agent.status.tenants || []).forEach((tenant) => {
    const heading = element("h3", tenant.name + (tenant.healthy ? "" : " - not loaded"));
    const button = element("button", "Reload");
    button.addEventListener("click", async () => {
      button.disabled = true;
      const result = await call("/api/agents/" + encodeURIComponent(agent.name) + "/tenants/" + encodeURIComponent(tenant.name) + "/reload", "POST").catch(() => null);
      button.textContent = result && !result.error ? "Reloaded" : "Reload failed";
      refresh();
    });
    heading.append(" ", button);
    details.append(heading);
    if (tenant.reloadError) details.append(element("p", "Last reload failed: " + tenant.reloadError, "bad"));
    details.append(table(["Device", "Protocol", "State", "Calls", "Errors", "Last error"], tenant.devices.map((device) => [
      device.name, device.protocol, pill(device.state, device.state === "up" ? "good" : device.state === "down" ? "bad" : "muted"),
      device.calls, device.errors, device.state === "down" ? device.lastError : ""])));
    if (tenant.jobs.length) {
      details.append(table(["Job", "Trigger", "Runs", "Failures", "Last error"], tenant.jobs.map((job) => [job.name, job.trigger, job.runs, job.failures, job.lastError || ""])));
    }
  });
  box.append(details);
  return box;
}

async function refresh() {
  try {
    const fleet = await call("/api/fleet");
    const unreachable = fleet.filter((agent) => !agent.reachable).length;
    const down = fleet.reduce((count, agent) => count + (agent.summary.devicesDown || 0), 0);
    const plural = (number, one, many) => number + " " + (number === 1 ? one : many);
    summary.textContent = plural(fleet.length, "agent", "agents") + " · " + (unreachable ? unreachable + " unreachable · " : "") + (down ? plural(down, "device", "devices") + " down" : "no devices down");
    summary.className = unreachable || down ? "bad" : "muted";
    const open = new Set([...content.querySelectorAll("details[open]")].map((node) => node.parentNode.querySelector("h2").textContent));
    const nodes = fleet.map(drawAgent);
    nodes.forEach((node) => { const details = node.querySelector("details"); if (details && open.has(node.querySelector("h2").textContent)) details.open = true; });
    content.replaceChildren(...nodes);
    loginError.textContent = "";
    login.hidden = true; content.hidden = false; signout.hidden = false;
  } catch (problem) {
    if (problem.message === "unauthorized") {
      stop();
      loginError.textContent = token ? "That token was not accepted." : "";
      token = ""; sessionStorage.removeItem("edge-manager-token");
    } else { summary.textContent = "The manager is not answering."; summary.className = "bad"; }
  }
}

function start() { refresh(); clearInterval(timer); timer = setInterval(refresh, 5000); }
function stop() { clearInterval(timer); login.hidden = false; content.hidden = true; signout.hidden = true; summary.textContent = "Not connected"; summary.className = "muted"; }

login.addEventListener("submit", (event) => {
  event.preventDefault();
  token = document.getElementById("token").value.trim();
  sessionStorage.setItem("edge-manager-token", token);
  document.getElementById("token").value = "";
  start();
});
signout.addEventListener("click", () => { token = ""; sessionStorage.removeItem("edge-manager-token"); stop(); });
if (token) start();
