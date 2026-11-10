"use strict";

// Colours per hazard type; tsunami is drawn dashed because it is part of the earthquakes.
const COLORS = {
  SEISMIC: "#c0392b",
  TSUNAMI: "#2471a3",
  VOLCANIC: "#7d3c98",
  WILDFIRE: "#d68910",
  COASTAL: "#17a589",
};
const REFRESH_MS = 30000;
const SVG = "http://www.w3.org/2000/svg";
const CHART = { width: 900, height: 280, left: 48, right: 16, top: 12, bottom: 32 };
const FAILURES = {
  invalid_range: "Pilihan rentang waktu tidak dikenal.",
  range_too_long: "Rentang ini terlalu panjang untuk bucket waktunya. Pilih rentang yang lebih pendek.",
  dependency_unavailable: "Aggregator tidak terjangkau, jadi tidak ada angka yang bisa ditampilkan.",
};

const byId = (id) => document.getElementById(id);

function el(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function svg(tag, attrs) {
  const node = document.createElementNS(SVG, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}

function colorOf(type) {
  return COLORS[type] || "#52606d";
}

async function load() {
  const range = byId("range").value;
  try {
    const response = await fetch("api/summary?range=" + encodeURIComponent(range), { cache: "no-store" });
    const body = await response.json();
    if (!response.ok) {
      showFailure(FAILURES[body.error] || "Ringkasan tidak dapat dibaca.");
      return;
    }
    render(body);
  } catch (error) {
    showFailure("Dashboard tidak dapat menghubungi server.");
  }
}

function showFailure(message) {
  const failure = byId("failure");
  failure.textContent = message;
  failure.hidden = false;
}

function render(page) {
  byId("failure").hidden = true;
  renderNotice(page);
  renderCards(page);
  renderTimeline(page.timeline, page.bucket);
  renderSeverity(page.by_severity);
  renderAreas(page.by_area);
  byId("generated").textContent = "Dihitung Aggregator pada " + new Date(page.generated_at).toLocaleString("id-ID");
}

function renderNotice(page) {
  const notice = byId("notice");
  notice.hidden = !page.partial;
  notice.textContent = page.partial ? page.notice : "";
}

function renderCards(page) {
  const cards = byId("cards");
  cards.replaceChildren();
  const total = el("div", undefined, "card total");
  total.append(el("div", page.total.toLocaleString("id-ID"), "count"), el("div", "Total kejadian", "label"));
  cards.append(total);
  for (const card of page.cards) {
    const node = el("div", undefined, "card");
    node.style.setProperty("--color", colorOf(card.hazard_type));
    node.append(el("div", card.count.toLocaleString("id-ID"), "count"), el("div", card.label, "label"));
    if (card.part_of) node.append(el("div", "Bagian dari gempa, tidak menambah total", "hint"));
    cards.append(node);
  }
}

function renderTimeline(series, bucket) {
  const chart = byId("timeline");
  chart.replaceChildren();
  const starts = [...new Set(series.flatMap((line) => line.points.map((point) => point.start)))].sort();
  const root = svg("svg", { viewBox: `0 0 ${CHART.width} ${CHART.height}`, role: "img",
    "aria-label": "Jumlah kejadian per jenis bahaya terhadap waktu" });
  chart.append(root);
  renderLegend(series);
  if (starts.length === 0) {
    root.append(svg("text", { x: CHART.width / 2, y: CHART.height / 2, "text-anchor": "middle", class: "empty" }));
    root.lastChild.textContent = "Belum ada kejadian pada rentang ini";
    return;
  }
  const max = Math.max(1, ...series.flatMap((line) => line.points.map((point) => point.count)));
  const scale = makeScale(starts, max);
  drawAxes(root, starts, max, scale, bucket);
  for (const line of series) drawLine(root, line, scale);
}

function makeScale(starts, max) {
  const innerWidth = CHART.width - CHART.left - CHART.right;
  const innerHeight = CHART.height - CHART.top - CHART.bottom;
  const step = starts.length > 1 ? innerWidth / (starts.length - 1) : 0;
  const offset = starts.length > 1 ? 0 : innerWidth / 2;
  const index = new Map(starts.map((start, i) => [start, i]));
  return {
    starts,
    x: (start) => CHART.left + offset + index.get(start) * step,
    y: (count) => CHART.top + innerHeight - (count / max) * innerHeight,
  };
}

function drawAxes(root, starts, max, scale, bucket) {
  const bottom = CHART.height - CHART.bottom;
  root.append(svg("line", { x1: CHART.left, y1: bottom, x2: CHART.width - CHART.right, y2: bottom, class: "axis" }));
  for (const value of [0, Math.round(max / 2), max]) {
    const y = scale.y(value);
    root.append(svg("line", { x1: CHART.left, y1: y, x2: CHART.width - CHART.right, y2: y, class: "axis" }));
    const label = svg("text", { x: CHART.left - 6, y: y + 4, "text-anchor": "end" });
    label.textContent = value.toLocaleString("id-ID");
    root.append(label);
  }
  const last = starts.length - 1;
  const picks = [...new Set([0, Math.floor(last / 2), last])];
  for (const i of picks) {
    const anchor = last === 0 ? "middle" : i === 0 ? "start" : i === last ? "end" : "middle";
    const label = svg("text", { x: scale.x(starts[i]), y: bottom + 18, "text-anchor": anchor });
    label.textContent = formatStart(starts[i], bucket);
    root.append(label);
  }
}

function formatStart(start, bucket) {
  const date = new Date(start);
  const options = bucket === "hour"
    ? { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", timeZone: "UTC" }
    : { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" };
  return date.toLocaleString("id-ID", options) + " UTC";
}

// drawLine fills missing buckets with zero, because the Aggregator omits empty buckets.
function drawLine(root, line, scale) {
  const counts = new Map(line.points.map((point) => [point.start, point.count]));
  const coordinates = scale.starts.map((start) => `${scale.x(start)},${scale.y(counts.get(start) || 0)}`);
  root.append(svg("polyline", { points: coordinates.join(" "), fill: "none", stroke: colorOf(line.hazard_type),
    "stroke-width": 2, "stroke-dasharray": line.hazard_type === "TSUNAMI" ? "6 4" : "none" }));
}

function renderLegend(series) {
  const legend = byId("legend");
  legend.replaceChildren();
  for (const line of series) {
    const item = el("span", line.label);
    item.style.setProperty("--color", colorOf(line.hazard_type));
    legend.append(item);
  }
}

function renderSeverity(rows) {
  const table = byId("severity");
  table.replaceChildren(headerRow(["Jenis bahaya", "Severity", "Jumlah", ""]));
  const max = Math.max(1, ...rows.map((row) => row.count));
  for (const row of rows) {
    const bar = el("div", undefined, "bar");
    bar.style.setProperty("--color", colorOf(row.hazard_type));
    bar.style.width = (100 * row.count / max) + "%";
    table.append(dataRow([row.label, row.severity, row.count.toLocaleString("id-ID")], bar));
  }
  if (rows.length === 0) table.append(dataRow(["Belum ada kejadian", "", ""]));
}

function renderAreas(rows) {
  const table = byId("areas");
  table.replaceChildren(headerRow(["Wilayah", "Jenis bahaya", "Jumlah"]));
  for (const row of rows) table.append(dataRow([row.area_name, row.label, row.count.toLocaleString("id-ID")]));
  if (rows.length === 0) table.append(dataRow(["Belum ada kejadian", "", ""]));
}

function headerRow(titles) {
  const row = el("tr");
  for (const title of titles) row.append(el("th", title));
  return row;
}

function dataRow(cells, extra) {
  const row = el("tr");
  cells.forEach((cell, i) => row.append(el("td", cell, i === 2 ? "count" : undefined)));
  if (extra) {
    const cell = el("td", undefined, "bar-cell");
    cell.append(extra);
    row.append(cell);
  }
  return row;
}

byId("range").addEventListener("change", load);
load();
setInterval(load, REFRESH_MS);
