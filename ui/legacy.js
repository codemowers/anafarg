/* Legacy view for browsers without ES modules (Firefox 3.5, old IE).
   ES3 only. Shows the server-rendered dashboard PNG and swaps in the next
   image only after it has loaded, so failures keep the last good image. */
(function () {
  var path = window.location.pathname, base = null, m;
  if ((m = /^\/public\/([^\/]+)\/([^\/]+)\/$/.exec(path))) { base = "/public/" + m[1] + "/" + m[2]; }
  else if ((m = /^\/d\/([^\/]+)\/$/.exec(path))) { base = "/d/" + m[1]; }
  else if ((m = /^\/dashboards\/([^\/]+)$/.exec(path))) { base = "/api/v1/dashboards/" + m[1]; }

  function start() {
    var mainEl = document.getElementById("main");
    if (!mainEl) { return; }
    if (!base) {
      mainEl.innerHTML = "<p style='padding:16px'>Open a dashboard link.</p>";
      return;
    }
    var width = document.documentElement.clientWidth || document.body.clientWidth || 1024;
    var height = document.documentElement.clientHeight || document.body.clientHeight || 0;
    if (width < 320) { width = 320; }
    var query = window.location.search.replace(/^\?/, "");
    var src = base + "/dashboard.png?width=" + width + (query ? "&" + query : "");
    // Dashboards with scroll: false fill the screen: ask for its height.
    try {
      var xhr = new XMLHttpRequest();
      xhr.open("GET", base + "/meta", false);
      xhr.send(null);
      if (xhr.status === 200 && /"scroll":\s*false/.test(xhr.responseText) && height > 200) {
        src += "&height=" + (height - 20);
      }
    } catch (e) { /* keep the natural height */ }
    var shown = document.createElement("img");
    shown.style.display = "block";
    shown.style.border = "0";
    shown.alt = "Dashboard";
    mainEl.innerHTML = "";
    mainEl.appendChild(shown);
    var status = document.createElement("div");
    status.style.font = "12px sans-serif";
    status.style.color = "#6b7280";
    status.style.padding = "4px 16px";
    mainEl.appendChild(status);
    var bar = document.getElementsByTagName("header")[0];
    if (bar) { bar.style.display = "none"; }

    function pad(n) { return n < 10 ? "0" + n : "" + n; }
    function load() {
      var next = new Image();
      next.onload = function () {
        shown.src = next.src;
        var d = new Date();
        status.innerHTML = "Updated " + pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds());
        status.style.color = "#6b7280";
      };
      next.onerror = function () {
        status.innerHTML = "Update failed; showing the last image.";
        status.style.color = "#b7791f";
      };
      next.src = src + "&t=" + new Date().getTime();
    }
    load();
    window.setInterval(load, 30000);
  }
  if (document.readyState === "complete" || document.readyState === "interactive") { start(); }
  else if (window.addEventListener) { window.addEventListener("load", start, false); }
  else if (window.attachEvent) { window.attachEvent("onload", start); }
})();
