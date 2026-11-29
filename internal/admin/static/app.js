"use strict";
// Client-side filtering only; the page is complete without this script.
document.addEventListener("DOMContentLoaded", () => {
  const tools = document.querySelector(".tools");
  const rows = Array.from(document.querySelectorAll("tbody tr"));
  if (!tools || rows.length === 0) return;
  tools.hidden = false;
  const filter = document.getElementById("filter");
  const kind = document.getElementById("kind");
  const attention = document.getElementById("attention");
  const shown = document.getElementById("shown");
  const empty = document.getElementById("empty");
  const apply = () => {
    const words = filter.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
    let count = 0;
    for (const row of rows) {
      const text = row.dataset.search.toLowerCase();
      const visible = words.every((word) => text.includes(word)) &&
        (kind.value === "" || row.dataset.kind === kind.value) &&
        (!attention.checked || row.dataset.attention === "true");
      row.hidden = !visible;
      if (visible) count++;
    }
    shown.textContent = `${count} / ${rows.length} 件`;
    if (empty) empty.hidden = count !== 0;
  };
  for (const control of [filter, kind, attention]) control.addEventListener("input", apply);
  apply();
});
