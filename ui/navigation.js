// One navigation model for application routes and explorer drill-downs.
// The active section appears once at the start of the trail. Other sections
// stay available in the primary navigation without duplicating that label.
export function renderBreadcrumbs(section, items = [], onRoot = null) {
  const sections = {
    dashboards: { label: "Dashboards", href: "/" },
    charts: { label: "Charts", href: "/charts" },
    explore: { label: "Explore", href: "/explore" },
  };
  const root = sections[section];
  const trail = document.getElementById("crumbs");
  const primary = document.getElementById("primary-nav");
  if (primary) for (const link of primary.querySelectorAll("a[data-section]")) {
    const active = link.dataset.section === section;
    link.hidden = active;
    link.removeAttribute("aria-current");
  }
  if (!trail) return;
  const nodes = [];
  const entries = root ? [{ ...root, onClick: onRoot }, ...items] : items;
  for (const [index, item] of entries.entries()) {
    if (index > 0) {
      const separator = document.createElement("span");
      separator.className = "crumb-separator";
      separator.textContent = "›";
      separator.setAttribute("aria-hidden", "true");
      nodes.push(separator);
    }
    const current = index === entries.length - 1;
    const node = document.createElement(!current && item.href ? "a" : "span");
    node.textContent = item.label;
    node.title = item.label;
    if (root && index === 0) node.className = "navlink on crumb-section";
    if (current) node.setAttribute("aria-current", "page");
    else if (item.href) {
      node.setAttribute("href", item.href);
      if (item.onClick) node.addEventListener("click", item.onClick);
    }
    nodes.push(node);
  }
  trail.replaceChildren(...nodes);
}
