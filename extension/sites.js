export const statusHost = "offramp.invalid";
const proxy = "SOCKS5 127.0.0.1:18793";

const badSite = { site: "", error: "Enter a site such as example.com." };
const localSite = { site: "", error: "Local and private addresses cannot be picked. The proxy refuses them, so the page would stop loading." };

function isLocal(host) {
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
    const [a, b] = host.split(".").map(Number);
    return a === 0 || a === 10 || a === 127 || a >= 224 || a === 100 && b >= 64 && b < 128 || a === 169 && b === 254 || a === 172 && b >= 16 && b < 32 || a === 192 && b === 168;
  }
  return /(^|\.)(localhost|local|lan|internal|home\.arpa)$/.test(host);
}

export function parseSite(text) {
  text = text.trim();
  let url;
  try {
    url = new URL(text.includes("://") ? text : "http://" + text);
  } catch {
    return badSite;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return badSite;
  const host = url.hostname.replace(/\.$/, "");
  if (isLocal(host)) return localSite;
  return /^[a-z0-9_-]+(\.[a-z0-9_-]+)+$/.test(host) ? { site: host, error: "" } : badSite;
}

export function pacScript(sites) {
  return `const sites = ${JSON.stringify([statusHost, ...sites])};
function FindProxyForURL(url, host) {
  host = host.toLowerCase();
  return sites.some(s => host === s || host.endsWith("." + s) || s === "www." + host) ? "${proxy}" : "DIRECT";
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
