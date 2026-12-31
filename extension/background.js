import { check, pacScript, readSites } from "./sites.js";

let queue = Promise.resolve();

async function apply() {
  const sites = await readSites();
  if (sites.length) {
    await chrome.proxy.settings.set({ scope: "regular", value: { mode: "pac_script", pacScript: { data: pacScript(sites), mandatory: true } } });
  } else {
    await chrome.proxy.settings.clear({ scope: "regular" });
  }
}

async function badge() {
  const state = await check();
  const bad = state !== "on" && state !== "empty";
  await chrome.action.setBadgeBackgroundColor({ color: "#c42b1c" });
  await chrome.action.setBadgeText({ text: bad ? "!" : "" });
  await chrome.action.setTitle({ title: bad ? "Offramp: picked sites are not working" : "Offramp" });
}

const refresh = () => queue = queue.then(apply).then(badge).catch(console.error);

chrome.runtime.onMessage.addListener((message, sender, answer) => {
  if (message !== "refresh") return;
  refresh().then(() => answer());
  return true;
});
chrome.runtime.onInstalled.addListener(refresh);
chrome.runtime.onStartup.addListener(refresh);
chrome.proxy.onProxyError.addListener(() => badge().catch(console.error));
chrome.alarms.onAlarm.addListener(() => badge().catch(console.error));
chrome.alarms.create("check", { periodInMinutes: 0.5 });
