export const element = (tag, className, text = "") => {
  const e = document.createElement(tag);
  if (className) e.className = className;
  e.textContent = text;
  return e;
};
export const set = (e, property, value) => { if (e[property] !== value) e[property] = value; };
export const write = (e, text) => set(e, "textContent", text);

export const arrange = (list, order) => {
  const chains = [];
  let longest = [];
  for (const node of list.children) {
    const at = order.indexOf(node);
    let best = [];
    for (const chain of chains) if (chain.at < at && chain.nodes.length > best.length) best = chain.nodes;
    const nodes = [...best, node];
    chains.push({ at, nodes });
    if (nodes.length > longest.length) longest = nodes;
  }
  const still = new Set(longest);
  order.forEach((node, i) => {
    if (still.has(node)) return;
    if (i) order[i - 1].after(node);
    else list.prepend(node);
  });
};

export const whileShown = poll => {
  let timer;
  const watch = () => {
    clearInterval(timer);
    if (document.hidden) return;
    poll();
    timer = setInterval(poll, 1000);
  };
  document.addEventListener("visibilitychange", watch);
  watch();
};

export const svg = (name, attributes) => {
  const e = document.createElementNS("http://www.w3.org/2000/svg", name);
  for (const [key, value] of Object.entries(attributes)) e.setAttribute(key, value);
  return e;
};

export const speed = (direction, label) => {
  const wrap = element("span"), arrow = svg("svg", { class: "arrow", "aria-hidden": "true" });
  arrow.append(svg("use", { href: "#" + direction }));
  const value = element("span");
  wrap.append(arrow, element("span", "sr", label), value);
  return { wrap, value };
};

export const message = e => e.message || String(e);
export const sortChoice = () => localStorage.getItem("sort") === "used" ? "used" : "name";
