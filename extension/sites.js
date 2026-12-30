export const statusHost = "offramp.invalid";
const proxy = "SOCKS5 127.0.0.1:18793";

export function parseSite(text) {
  text = text.trim();
  let url;
  try {
    url = new URL(text.includes("://") ? text : "http://" + text);
  } catch {
    return "";
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return "";
  const host = url.hostname.replace(/\.$/, "").replace(/^www\.(?=.+\.)/, "");
  return /^[a-z0-9_-]+(\.[a-z0-9_-]+)+$/.test(host) ? host : "";
}

export function pacScript(sites) {
  return `const sites = ${JSON.stringify([statusHost, ...sites])};
function FindProxyForURL(url, host) {
  host = host.toLowerCase();
  return sites.some(s => host === s || host.endsWith("." + s)) ? "${proxy}" : "DIRECT";
}`;
}

export async function readSites() {
  return (await chrome.storage.local.get({ sites: [] })).sites;
}

export async function check() {
  const sites = await readSites();
  if (!sites.length) return "empty";
  const { levelOfControl } = await chrome.proxy.settings.get({});
  if (levelOfControl !== "controlled_by_this_extension") return "blocked";
  try {
    const answer = await fetch(`http://${statusHost}/`, { cache: "no-store", signal: AbortSignal.timeout(5000) });
    return (await answer.text()) === "on" ? "on" : "off";
  } catch {
    return "noproxy";
  }
}
