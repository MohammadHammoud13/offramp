# Browser extension: what was done and why

Read this first if the work was interrupted. The first step without `[x]` is where it stopped.

## Steps

- [x] **1. Proxy** (`proxy/main.go`): a small SOCKS5 program on `127.0.0.1:18793`
- [x] **2. Extension** (`extension/`): pick sites, send only those to the proxy, show when something is wrong
- [x] **3. Automatic checks** of the proxy and of the extension in Chrome 159, kept outside the repo
- [ ] **4. Pull request** from the branch `browser-extension`
- [ ] **5. Check by hand with Offramp and a VPN**: needs administrator rights, steps in `README.md`
- [ ] **6. Ask Mohammad, then move the proxy into Offramp**, so that people install one program

## Why it is built this way

- **It relies on the engine.** The proxy has no way to skip the VPN by itself. Offramp's engine makes it direct, because the proxy is checked like any other app. Before each connection the proxy looks for the engine's single instance lock, and refuses the site if the engine is not running.
- **`engine/` and `window/` are not changed.** `engine/` decides what leaves the VPN, so Mohammad must agree to changes there first. The proxy only calls the existing `engine.OwnerPath`.
- **It fails closed.** The rule given to Chrome has no second choice for picked sites, so they fail to load instead of taking another path. Sites that are not picked never reach the proxy.
- **Only Chrome may use the proxy.** An open local proxy would let any program skip the VPN. The proxy asks Windows which program is connecting and refuses all but Chrome in Program Files.
- **No private addresses.** A web page must not reach the PC or the home network through the proxy.
- **Nothing is picked at first.** Until a site is picked, the extension does not touch Chrome's proxy settings.

## What was checked

The checks used a stand-in for the engine's lock, without the real engine or a VPN:

- A picked site and its subdomains go through the proxy. Another site in the same browser does not.
- With the proxy closed or the engine off, the picked site fails, the other site loads and the popup says why.
- Removing the last site gives the proxy settings back.
- The proxy refuses other programs, private addresses, UDP and IPv6.

**Not checked yet:** that a picked site shows the real address while another shows the VPN address. That is step 5.
