# Embedding and displays

How to show Anafarg dashboards outside its own UI. The rendering design is in [DESIGN.md](../DESIGN.md#old-clients-and-the-framebuffer); link publication is specified in [Dashboard links](sharing.md).

## Web components

```html
<script type="module" src="https://anafarg.example/embed/anafarg.js"></script>
<anafarg-dashboard src="https://anafarg.example" name="namespace-resources"
                   vars="namespace=shop" range="6h" hide-title></anafarg-dashboard>
<anafarg-chart src="https://anafarg.example" name="node-cpu" height="240"></anafarg-chart>
```

Set `element.getToken = async () => token` with an issuer-signed JWT access token for Anafarg's audience; the calling origin must be in `ALLOWED_ORIGINS`. Variables bound in `vars` are hidden and the rest stay selectable. RBAC denials render inside the panel.

## Browsers and old clients

A dashboard link URL (`/d/TOKEN/` or `/public/NAMESPACE/NAME/`) opens in modern browsers. Old browsers, smart TVs and media players connect to an `anafarg-fb` on their LAN instead (`-listen`, below); the server renders no images.

## anafarg-fb

The helper renders link dashboards on a Linux framebuffer or, when `WAYLAND_DISPLAY` is set, in a fullscreen Wayland window (amd64, arm64, armv7):

```sh
CGO_ENABLED=0 GOARCH=arm64 go build -o anafarg-fb ./cmd/anafarg-fb
./anafarg-fb -url https://anafarg.example/d/TOKEN/ -var node=worker-1 -fb /dev/fb0
./anafarg-fb -url https://anafarg.example/public/-/lab-status/ -list-vars
./anafarg-fb -url https://anafarg.example/public/-/lab-status/ -png out.png -width 800 -height 480
./anafarg-fb -slide 2 \
  -url 'https://anafarg.example/dashboards/cluster-resources' \
  -url 'https://anafarg.example/dashboards/namespace-resources?var-namespace=monitoring'
```

`-discover` lists the links visible through your kubeconfig (all contexts, or `-contexts a,b`) and prints an equivalent command with one `-url` per link, which then runs without kubectl or a login. Links that are not `Ready` are skipped; contexts needing an interactive login time out after 20 seconds.

`-output wayland|fbdev` forces an output; under Wayland the helper goes fullscreen on every monitor (`-screens DP-1,HDMI-A-1` picks some, `-list-screens` lists them) and `-windowed` starts in a borderless window instead. Moving the mouse shows an exit button in the top-right corner of each screen; drag to move a window, F or double-click toggles fullscreen, Left/Right step through the rotation, 1–9 pick the range (15m to 90d) and Esc quits.

`-listen :8792` also serves the rotation to other machines on the LAN, which need nothing installed: open `http://HELPER:8792/` in any browser (Firefox 3.5, IE on XP, a smart TV) or `http://HELPER:8792/screen.mkv` in VLC. Each one becomes another screen showing a different view, rendered at its own window size; add `?scale=2` for larger text across a room. Under Wayland the monitors and network screens share the rotation; `-output none` runs the helper as a pure proxy with only network screens. The helper keeps its own monitors from blanking or locking while it runs (`-keep-awake=false` turns that off); as a proxy it leaves the machine's screensaver alone. Browsers cannot keep their screen on: on an XP machine, turn the screensaver and monitor power-off off in Windows, or use VLC, which blocks them while playing.

A dashboard taller than the screen is split into pages at section headings ("2/7" in the header), and every page and every `-url` rotate on the same clock every `-cycle` (default 30s). With several screens, neighbouring screens show consecutive pages of the same dashboard, so two portrait monitors read as one tall page. `/dev/fb0` only shows when no desktop owns the screen.
