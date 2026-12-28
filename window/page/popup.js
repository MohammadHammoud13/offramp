import { Call } from "/wails/runtime.js";
import { element, write, set, speed, arrange, whileShown, message, sortChoice } from "./common.js";

const $ = id => document.getElementById(id);
const list = $("list");
const rows = new Map();
let polling = false, actionFailure = "", pollFailure = "";

function makeRow() {
  const root = element("li"), name = element("b"), amount = element("span", "num"), down = speed("down", "Download ");
  amount.append(down.wrap);
  root.append(name, amount);
  return { root, name, down };
}

function draw(popup) {
  write($("state"), popup.State);
  write($("note"), popup.Note);
  write($("usedVpn"), popup.VPNUsed);
  write($("usedDirect"), popup.DirectUsed);
  set($("note"), "hidden", !popup.Note);
  const wanted = popup.Rows || [];
  set(list, "hidden", !wanted.length);
  const keep = new Set(wanted.map(r => r.Path));
  for (const [path, row] of rows) if (!keep.has(path)) { row.root.remove(); rows.delete(path); }
  arrange(list, wanted.map(data => {
    let row = rows.get(data.Path);
    if (!row) rows.set(data.Path, row = makeRow());
    write(row.name, data.Name);
    set(row.name, "title", data.Path);
    write(row.down.value, data.Down);
    return row.root;
  }));
}

function show() {
  const warnings = [actionFailure, pollFailure].filter(Boolean);
  set($("warn"), "hidden", !warnings.length);
  write($("warnText"), warnings.join("\n"));
}

async function poll() {
  if (polling) return;
  polling = true;
  try {
    const next = await Call.ByName("main.Service.Popup", sortChoice());
    pollFailure = "";
    if (next) draw(next);
  } catch (e) {
    pollFailure = message(e);
  }
  show();
  polling = false;
}

async function press(method) {
  actionFailure = "";
  try {
    await Call.ByName("main.Shell." + method);
  } catch (e) {
    actionFailure = message(e);
    show();
  }
}

$("open").onclick = () => press("Open");
$("quit").onclick = () => press("Quit");
whileShown(poll);
