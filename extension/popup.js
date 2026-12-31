import { check, parseSite, readSites } from "./sites.js";

const $ = id => document.getElementById(id);
const states = {
  empty: "No site is picked. Every site uses the VPN.",
  on: "Offramp is running.",
  off: "Offramp is not running. Picked sites will not load until you start it.",
  noproxy: "The Offramp proxy is not answering. Start offramp-proxy.exe. If it is already running, it refused this browser: it accepts only Chrome installed in Program Files. Picked sites will not load until this is fixed.",
  blocked: "Another extension or a policy controls the proxy settings, so picks have no effect."
};
let here = "";

async function draw() {
  const sites = await readSites();
  $("list").replaceChildren(...sites.map(site => {
    const row = document.createElement("li"), name = document.createElement("span"), remove = document.createElement("button");
    name.textContent = site;
    remove.textContent = "Remove";
    remove.setAttribute("aria-label", "Remove " + site);
    remove.onclick = () => save(list => list.filter(s => s !== site));
    row.append(name, remove);
    return row;
  }));
  $("current").hidden = !here || sites.includes(here);
  $("current").textContent = "Add " + here;
  const state = await check();
  $("state").textContent = states[state];
  $("state").className = state === "on" || state === "empty" ? "" : "bad";
}

async function save(change) {
  $("error").textContent = "";
  await chrome.storage.local.set({ sites: change(await readSites()) });
  await chrome.runtime.sendMessage("refresh");
  await draw();
}

const add = site => save(list => [...new Set([...list, site])].sort());

$("add").onsubmit = async e => {
  e.preventDefault();
  const { site, error } = parseSite($("site").value);
  if (!site) {
    $("error").textContent = error;
    return;
  }
  $("site").value = "";
  await add(site);
};
$("current").onclick = () => add(here);

const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
here = parseSite(tab?.url || "").site;
await draw();
