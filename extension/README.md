# Offramp for Chrome

Pick the websites that skip the VPN. Picked sites use your normal internet. Every other site stays on the VPN. Nothing is picked at first.

```text
picked site  ->  offramp-proxy.exe (checked in Offramp)  ->  normal internet
other sites  ->  Chrome (not checked)                    ->  VPN
```

It needs Offramp running in the background. While Offramp or the proxy is closed, picked sites do not load and the extension shows a red **!**. They are never sent another way.

## Set up

1. In the repository root, run `go build -o offramp-proxy.exe ./proxy`. Put the program in a folder that other programs cannot write to.
2. Connect the VPN, start Offramp and start `offramp-proxy.exe`. The proxy needs no administrator rights.
3. In Offramp, choose **Add app** and pick `offramp-proxy.exe`. Leave Chrome unchecked.
4. In Chrome, open `chrome://extensions`, turn on **Developer mode**, choose **Load unpacked** and pick this `extension` folder.

## Check that it works

1. Pick `ipify.org` in the extension.
2. Open `https://api.ipify.org`. It must show your real address.
3. Open `https://ifconfig.me/ip` in the same browser. It must show the VPN address.
4. Quit Offramp and reload the first page. It must fail to load.

If step 2 shows the VPN address, `offramp-proxy.exe` is not checked in Offramp. The extension cannot see this.

## Limits

- Only Chrome installed in Program Files may use the proxy. This stops other programs from using it directly, but not a program that controls Chrome itself.
- Picking `example.com` includes all its subdomains. Picking `www.example.com` also includes `example.com` itself, but not its other subdomains.
- A page also loads from other domains. They stay on the VPN unless you pick them too.
- Picked sites work over IPv4 and TCP only. Local and private addresses are refused.
- WebRTC does not use the proxy, so calls on a picked site use the VPN.
- Name lookups follow the rules in the main README, so they usually go through the VPN.
- While a site is picked, the extension replaces any proxy set in Windows, and sites that are not picked do not use that proxy.
- Removing a site does not close a connection that is already open. Reload the tab.
- Chrome may show a saved copy of a picked page while Offramp is closed. Reload to ask the site again.
