import { Call } from "/wails/runtime.js";
import { element, write, set, svg, speed, arrange, whileShown, message, sortChoice } from "./common.js";

const $ = id => document.getElementById(id);
const list = $("list");
const rows = new Map();
let generation = 0, pending = 0, queue = Promise.resolve();
let polling = false, adding = false, actionFailure = "", pollFailure = "", view = null, ids = 0;
let pressed = false, keyboard = false, hovered = false, chosen = false;
const scroll = list.parentElement;

const total = id => {
  const box = $(id).querySelector(".num");
  const down = speed("down", "Download "), up = speed("up", "Upload "), text = element("span");
  const used = $(id).querySelector(".used");
  box.append(down.wrap, " ", up.wrap, text);
  return value => {
    set(text, "hidden", !value.Text);
    set(down.wrap, "hidden", !!value.Text);
    set(up.wrap, "hidden", !!value.Text);
    write(text, value.Text);
    write(down.value, value.Down);
    write(up.value, value.Up);
    write(used, value.Used + " used");
  };
};
const totalVpn = total("totalVpn"), totalDirect = total("totalDirect");

function makeRow(path) {
  const id = "app" + ++ids;
  const root = element("label", "app");
  const check = element("input");
  check.type = "checkbox";
  const text = element("span", "text"), name = element("b"), note = element("small");
  name.id = id + "n";
  note.id = id + "f";
  text.append(name, note);
  const amount = element("span", "num"), down = speed("down", "Download "), status = element("small", "status");
  const used = element("small", "used");
  amount.append(down.wrap, status, used);
  const route = element("span", "route");
  route.id = id + "r";
  check.setAttribute("aria-labelledby", name.id);
  check.setAttribute("aria-describedby", note.id + " " + route.id);
  const rail = svg("svg", { class: "rail", "aria-hidden": "true" });
  const ribbon = svg("g", { class: "ribbon", transform: "translate(2.802 2.556) scale(0.6684)" });
  ribbon.append(svg("path", { class: "back", d: "M4.36 37.57L19.04 29.09V62L4.36 53.52ZM38.39 17.92L44.96 14.13H59.64V22.61L38.39 34.87Z" }), svg("path", { class: "front", d: "M4.36 37.57L19.04 46.04V62L4.36 53.52Z" }));
  rail.append(svg("path", { class: "road", d: "M22 -1V57" }), ribbon);
  root.append(check, text, amount, route, rail);
  check.onchange = async () => {
    const byKey = keyboard;
    await act("SetDirect", path, check.checked);
    if (byKey) root.scrollIntoView({ block: "nearest" });
  };
  return { root, check, name, note, down, status, used, route };
}

function drawFolders(folders) {
  set($("noFolders"), "hidden", !!folders.length);
  const shown = JSON.stringify(folders);
  if ($("folders").dataset.shown === shown) return;
  $("folders").dataset.shown = shown;
  $("folders").replaceChildren(...folders.map(path => {
    const item = element("li"), remove = element("button", "", "Remove");
    remove.type = "button";
    remove.setAttribute("aria-label", "Remove " + path);
    remove.onclick = async () => {
      await act("RemoveVPN", path);
      $("addVpn").focus();
    };
    item.append(element("span", "", path), remove);
    return item;
  }));
}

function draw() {
  if (pressed) return;
  const warnings = [...(view?.Warnings || []), actionFailure, pollFailure].filter(Boolean);
  set($("warn"), "hidden", !warnings.length);
  write($("warnText"), warnings.join("\n"));
  if (!view) return;
  set($("totals"), "hidden", false);
  write($("state"), view.State);
  write($("detail"), view.Detail);
  totalVpn(view.VPN);
  totalDirect(view.Direct);
  set($("bypassRow"), "hidden", !view.SwitchShown);
  set($("bypass"), "checked", view.SwitchOn);
  set($("retry"), "hidden", !view.Retry);
  set(list, "disabled", view.Locked);
  set($("meter"), "disabled", view.Locked);
  set($("add"), "disabled", view.Locked || adding);
  set($("meter"), "checked", view.ShowMeter);
  set($("folderBox"), "disabled", view.Locked);
  set($("addVpn"), "disabled", view.Locked || adding);
  drawFolders(view.VPNFolders || []);
  set($("startup"), "checked", view.StartupOn);
  set($("startup"), "disabled", !view.StartupAllowed && !view.StartupOn);
  const why = view.StartupAllowed ? "" : "To use this, move Offramp to " + view.StartupHome;
  set($("startupWhy"), "hidden", !why);
  write($("startupWhy"), why);

  const wanted = view.Rows || [];
  const keep = new Set(wanted.map(r => r.Path));
  for (const [path, row] of rows) if (!keep.has(path)) { row.root.remove(); rows.delete(path); }
  const order = wanted.map(data => {
    let row = rows.get(data.Path);
    if (!row) rows.set(data.Path, row = makeRow(data.Path));
    write(row.name, data.Name);
    write(row.note, data.Note);
    set(row.name, "title", data.Path);
    set(row.note, "title", data.Note);
    set(row.check, "checked", data.Checked);
    if (row.root.classList.contains("direct") !== data.Exit) row.root.classList.toggle("direct");
    write(row.route, data.Route);
    set(row.down.wrap, "hidden", !data.Down);
    write(row.down.value, data.Down);
    write(row.status, data.Status);
    write(row.used, data.Used);
    return row.root;
  });
  const focused = document.activeElement;
  if (hovered && !chosen && sortChoice() === "used") {
    for (const node of order) if (!node.isConnected) list.append(node);
  } else {
    arrange(list, order);
    chosen = false;
  }
  if (document.activeElement !== focused && list.contains(focused)) focused.focus({ preventScroll: true });
}

async function call(method, ...args) {
  return Call.ByName("main.Service." + method, ...args);
}

async function act(method, ...args) {
  const mine = ++generation, holds = !method.startsWith("Add");
  if (holds) pending++;
  actionFailure = "";
  const answer = queue.then(() => call(method, ...args));
  queue = answer.catch(() => {});
  let next;
  try {
    next = await answer;
    view = next;
  } catch (e) {
    actionFailure = message(e);
  }
  if (holds) pending--;
  if (mine === generation) {
    chosen = true;
    generation++;
    draw();
  }
  return next;
}

async function poll() {
  if (polling) return;
  polling = true;
  const mine = generation;
  try {
    const next = await call("View", sortChoice());
    pollFailure = "";
    if (next && mine === generation && !pending) view = next;
  } catch (e) {
    pollFailure = message(e);
  } finally {
    polling = false;
  }
  if (!pending) draw();
}

$("sort").value = sortChoice();
$("sort").onchange = e => {
  localStorage.setItem("sort", e.target.value);
  act("View", sortChoice());
};
scroll.addEventListener("pointerenter", () => hovered = true);
scroll.addEventListener("pointerleave", () => {
  hovered = false;
  if (!pending) draw();
});
$("bypass").onchange = e => act("SetBypass", e.target.checked);
$("meter").onchange = e => act("SetMeter", e.target.checked);
$("startup").onchange = e => act("SetStartup", e.target.checked);
$("retry").onclick = () => act("Retry");
async function choose(method) {
  adding = true;
  $("add").disabled = $("addVpn").disabled = true;
  const next = await act(method);
  adding = false;
  draw();
  return next;
}
$("addVpn").onclick = async () => {
  await choose("AddVPN");
  $("addVpn").focus();
};
$("add").onclick = async () => {
  const next = await choose("Add");
  const row = next && rows.get(next.Focus);
  if (row) {
    row.root.scrollIntoView({ block: "nearest" });
    row.check.focus();
  }
};

function showSettings(on) {
  $("head").hidden = $("panelApps").hidden = on;
  $("subhead").hidden = $("panelSettings").hidden = !on;
}
$("gear").onclick = () => {
  showSettings(true);
  $("back").focus();
};
$("back").onclick = () => {
  showSettings(false);
  $("gear").focus();
};
document.addEventListener("visibilitychange", () => {
  if (document.hidden) showSettings(false);
});

const release = () => setTimeout(() => {
  pressed = false;
  if (!pending) draw();
});
list.addEventListener("pointerdown", () => pressed = true);
addEventListener("pointerup", release);
addEventListener("pointercancel", release);
addEventListener("pointerdown", () => keyboard = false, true);
addEventListener("keydown", () => keyboard = true, true);

whileShown(poll);
