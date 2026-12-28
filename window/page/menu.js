import { Call } from "/wails/runtime.js";
import { write, set, whileShown, message } from "./common.js";

const $ = id => document.getElementById(id);
const menu = $("menu");
let polling = false, busy = false, changes = 0, state = "", actionFailure = "", pollFailure = "";

function draw(view) {
  state = view.State === "On" ? view.Detail : view.State;
  set($("bypass"), "hidden", !view.SwitchShown);
  set($("bypass"), "ariaChecked", String(view.SwitchOn));
  set($("meter"), "ariaChecked", String(view.ShowMeter));
  set($("meter"), "disabled", view.Locked);
}

function show() {
  const text = actionFailure || pollFailure || state;
  write($("state"), text);
  set($("state"), "title", text);
}

async function poll() {
  if (polling) return;
  polling = true;
  const before = changes;
  try {
    const next = await Call.ByName("main.Service.Menu");
    pollFailure = "";
    if (before === changes && !busy) draw(next);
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
  }
  show();
}

async function flip(button, method) {
  if (busy) return;
  busy = true;
  changes++;
  actionFailure = "";
  const wanted = button.ariaChecked !== "true";
  try {
    const view = await Call.ByName("main.Service." + method, wanted);
    draw(view);
    if (method === "SetMeter" && view.ShowMeter !== wanted) actionFailure = "Not saved. Open Offramp for details.";
  } catch (e) {
    actionFailure = message(e);
  }
  busy = false;
  show();
}

function reset() {
  if (document.hidden) return;
  actionFailure = "";
  menu.focus();
  show();
}

document.addEventListener("keydown", e => {
  const items = [...menu.querySelectorAll("[role^=menuitem]")].filter(i => !i.hidden && !i.disabled);
  const at = items.indexOf(document.activeElement);
  const next = { ArrowDown: (at + 1) % items.length, ArrowUp: (at > 0 ? at : items.length) - 1, Home: 0, End: items.length - 1 }[e.key];
  if (next === undefined) return;
  e.preventDefault();
  items[next].focus();
});

$("open").onclick = () => press("Open");
$("apps").onclick = () => press("Apps");
$("quit").onclick = () => press("Quit");
$("bypass").onclick = () => flip($("bypass"), "SetBypass");
$("meter").onclick = () => flip($("meter"), "SetMeter");
document.addEventListener("visibilitychange", reset);
reset();
whileShown(poll);
