// Apply saved appearance before styles load, avoiding a flash on navigation.
(() => {
  const key = "anafarg.theme";
  const system = matchMedia("(prefers-color-scheme: dark)");
  let choice;
  try { choice = localStorage.getItem(key); } catch { /* use system appearance */ }
  const valid = value => value === "dark" || value === "light";
  const apply = () => {
    const theme = valid(choice) ? choice : system.matches ? "dark" : "light";
    const changed = document.documentElement.dataset.theme !== theme;
    document.documentElement.dataset.theme = theme;
    const select = document.getElementById("theme");
    if (select) select.value = theme;
    if (changed) dispatchEvent(new Event("anafarg-theme"));
  };
  apply();
  system.addEventListener("change", apply);
  addEventListener("storage", event => {
    if (event.key !== key && event.key !== null) return;
    choice = event.newValue;
    apply();
  });
  document.addEventListener("DOMContentLoaded", () => {
    const select = document.getElementById("theme");
    apply();
    select.addEventListener("change", () => {
      choice = select.value;
      try { localStorage.setItem(key, choice); } catch { /* retain choice for this page */ }
      apply();
    });
  });
})();
