---
name: visualization
description: Create interactive charts, plots and simulations directly in chat with HTML, JavaScript and Observable Plot. No Runner is needed for self-contained examples.
---

# Visualization

Give a brief takeaway and put one self-contained HTML fragment in a fenced `visualization` block in your final reply. For source code examples use an ordinary `html` fence. Use accurate data, label units and identify any assumptions.

- The client supplies `Plot` and `d3` as globals. Put a classic inline script after the markup. Use no imports, remote assets, network requests, storage, parent access or native APIs.
- Treat data as untrusted. Embed only the needed values. Escape `<` as `\u003c` in JSON inside scripts. Use `textContent` for labels. Never execute data as code.
- Render immediately, then redraw on input and width changes. Use labeled native controls with unique IDs so their values can survive resizing and theme changes. Inherit colors and use `currentColor`, `Canvas` and `CanvasText` for both themes.
- The client provides full screen and PNG export. Make the first visible SVG or canvas the chart. Include important labels within it for export.

```visualization
<label>Mean <input id="mean" type="range" min="-2" max="2" step="0.1" value="0"></label>
<label>Standard deviation <input id="sd" type="range" min="0.5" max="2" step="0.1" value="1"></label>
<div id="chart"></div>
<script>
const chart = document.getElementById("chart")
const mean = document.getElementById("mean")
const sd = document.getElementById("sd")
function draw() {
  const m = mean.valueAsNumber, s = sd.valueAsNumber
  const points = d3.range(-8, 8.01, 0.025).map(x => ({
    x, y: Math.exp(-0.5 * ((x - m) / s) ** 2) / (s * Math.sqrt(2 * Math.PI))
  }))
  chart.replaceChildren(Plot.plot({
    width: chart.clientWidth, height: 280, marginTop: 32,
    y: {label: "Density", grid: true, domain: [0, 0.85]},
    marks: [
      Plot.areaY(points, {x: "x", y: "y", fill: "#4389e6", fillOpacity: 0.2}),
      Plot.ruleX([m], {strokeDasharray: "4,4", strokeOpacity: 0.4}),
      Plot.lineY(points, {x: "x", y: "y", stroke: "#4389e6", strokeWidth: 2}),
      Plot.text(["μ = " + m + "   σ = " + s], {frameAnchor: "top-right", dy: -20})
    ]
  }))
}
mean.oninput = sd.oninput = draw
draw()
new ResizeObserver(draw).observe(chart)
</script>
```
