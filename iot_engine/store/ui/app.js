"use strict";
// Lists what the store offers. Everything from the index is put on the page
// as text, never as markup.

const list = document.getElementById("packages");
const count = document.getElementById("count");
const search = document.getElementById("search");
const type = document.getElementById("type");
let entries = [];

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function compare(a, b) {
  const parse = (version) => version.split("-")[0].split(".").map(Number);
  const first = parse(a), second = parse(b);
  for (let i = 0; i < 3; i++) if ((first[i] || 0) !== (second[i] || 0)) return (first[i] || 0) - (second[i] || 0);
  return 0;
}

// One card per package: its newest version, and the platforms it exists for.
function latest(all) {
  const byName = new Map();
  all.forEach((entry) => {
    const known = byName.get(entry.name);
    if (!known || compare(entry.version, known.version) > 0) byName.set(entry.name, { ...entry, platforms: new Set() });
  });
  all.forEach((entry) => {
    const known = byName.get(entry.name);
    if (known.version === entry.version && entry.platform) known.platforms.add(entry.platform);
  });
  return [...byName.values()].sort((a, b) => a.name.localeCompare(b.name));
}

function draw() {
  const term = search.value.trim().toLowerCase();
  const shown = latest(entries).filter((entry) => {
    if (type.value && entry.type !== type.value) return false;
    const text = (entry.name + " " + (entry.description || "") + " " + (entry.protocols || []).join(" ")).toLowerCase();
    return !term || text.includes(term);
  });
  count.textContent = shown.length + (shown.length === 1 ? " package" : " packages");
  list.replaceChildren(...shown.map((entry) => {
    const card = element("article");
    const heading = element("div", undefined, "row");
    heading.append(element("h2", entry.name), element("span", entry.version, "muted small"), element("span", entry.type, "pill " + entry.type));
    card.append(heading);
    card.append(element("p", entry.description || "No description."));
    const facts = [];
    if (entry.protocols && entry.protocols.length) facts.push("Protocols: " + entry.protocols.join(", "));
    if (entry.requires && entry.requires.length) facts.push("Needs: " + entry.requires.join(", "));
    if (entry.platforms.size) facts.push("Built for: " + [...entry.platforms].sort().join(", "));
    if (entry.author) facts.push("By " + entry.author);
    if (entry.license) facts.push(entry.license);
    if (facts.length) card.append(element("p", facts.join(" · "), "muted small"));
    card.append(element("code", "iot_engine store install -store " + location.origin + " " + entry.name));
    return card;
  }));
}

search.addEventListener("input", draw);
type.addEventListener("change", draw);
document.getElementById("filters").addEventListener("submit", (event) => event.preventDefault());

fetch("index.json").then((response) => response.json()).then((index) => {
  entries = index.packages || [];
  draw();
}).catch(() => { count.textContent = "The index could not be loaded."; });
