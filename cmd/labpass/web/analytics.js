"use strict";
const el = id => document.getElementById(id);
const fmt = (v, digits = 2) => v.toLocaleString("id-ID", {maximumFractionDigits: digits});
const bytes = n => n >= 1048576 ? fmt(n / 1048576) + " MiB" : n >= 1024 ? fmt(n / 1024) + " KiB" : n + " B";
const names = {"aes-gcm":"AES-GCM","des-cbc":"DES-CBC","rc4":"RC4","aes-cbc":"AES-CBC (kontrol)"};
function table(target, headers, rows) {
  const t = document.createElement("table");
  const head = t.createTHead().insertRow();
  for (const text of headers) { const cell = document.createElement("th"); cell.textContent = text; head.append(cell); }
  const body = t.createTBody();
  for (const row of rows) {
    const tr = body.insertRow();
    for (const value of row) tr.insertCell().textContent = value;
  }
  target.classList.add("scroll");
  target.replaceChildren(t);
}
function bars(target, series) {
  const max = Math.max(1, ...series.map(x => x[1]));
  target.replaceChildren();
  for (const [label, value] of series) {
    const row = document.createElement("div");
    row.className = "metric-bar";
    const title = document.createElement("span");
    title.textContent = label;
    const track = document.createElement("div");
    track.className = "track";
    const bar = document.createElement("div");
    bar.className = "fill";
    bar.style.width = 100 * value / max + "%";
    track.append(bar);
    const number = document.createElement("output");
    number.textContent = fmt(value);
    row.append(title, track, number);
    target.append(row);
  }
}
function activity(a) {
  el("file-count").textContent = a.Files;
  const legacyOnly = a.Files > 0 && a.Measured === 0;
  el("original-size").textContent = legacyOnly ? "Belum tersedia" : bytes(a.OriginalBytes);
  el("encrypted-size").textContent = legacyOnly ? "Belum tersedia" : bytes(a.EncryptedBytes);
  el("coverage").textContent = a.Files > a.Measured ? "Ukuran dan waktu terukur untuk " + a.Measured + " dari " + a.Files + " berkas. Metrik historis lainnya belum tersedia." : "";
  const sources = {upload:"Unggahan",photo:"Foto",video:"Video",unknown:"Belum tersedia"};
  bars(el("sources"), Object.entries(a.Sources).map(([s,n]) => [sources[s],n]));
  if (a.Ciphers?.length) table(el("activity-table"), ["Algoritma","Salinan","Ukuran total","Rata-rata per berkas"], a.Ciphers.map(c => [names[c.Name],c.Copies,bytes(c.Bytes),fmt(c.MeanMS,3) + " ms"]));
  else el("activity-table").textContent = "Pengukuran belum tersedia.";
}
let lastID = 0;
function results(last) {
  if (!last?.Result || lastID === last.ID) return;
  lastID = last.ID;
  el("results").hidden = false;
  const result = last.Result;
  el("run-meta").textContent = new Date(last.Finished).toLocaleString("id-ID") + " · " + (last.Mode === "quick" ? "Cepat" : "Lengkap") + " · median " + result.Samples + " pengulangan";
  const sizes = [...new Set(result.Rows.filter(r => r.Bytes).map(r => r.Bytes))];
  el("size").replaceChildren(...sizes.map(s => new Option(bytes(s), s)));
  function draw() {
    const size = Number(el("size").value);
    const rows = result.Rows.filter(r => r.Bytes === size);
    const enc = rows.filter(r => r.Operation === "encrypt");
    bars(el("chart"), enc.map(r => [names[r.Cipher],r.MiBPerSecond]));
    table(el("cipher-table"), ["Algoritma","Enkripsi (MiB/s)","Dekripsi (MiB/s)","Tambahan ukuran"], enc.map(r => [names[r.Cipher],fmt(r.MiBPerSecond),fmt(rows.find(d => d.Cipher === r.Cipher && d.Operation === "decrypt").MiBPerSecond),bytes(r.Overhead)]));
    const labels = {derive_keys:"Derivasi kunci",wrap_secret:"Bungkus kunci",unwrap_secret:"Buka kunci",upload_x3:"Buat tiga salinan"};
    const costs = result.Rows.filter(r => r.Bytes === 0 || (r.Bytes === size && r.Operation === "upload_x3"));
    table(el("cost-table"), ["Operasi","Median (ms)"], costs.map(r => [labels[r.Operation],fmt(r.Milliseconds,4)]));
  }
  el("size").onchange = draw;
  draw();
}
async function refresh() {
  try {
    const response = await fetch("/analytics/data", {headers:{Accept:"application/json"}});
    if (response.redirected) { location.assign(response.url); return; }
    if (!response.ok) throw Error("Analitik gagal dimuat.");
    const data = await response.json();
    activity(data.activity);
    results(data.last);
    const job = data.run;
    const running = job?.State === "running";
    el("benchmark").querySelector("button").disabled = running;
    el("progress").hidden = !running;
    el("progress").value = job?.Progress || 0;
    const states = {running:"Pengukuran sedang berjalan",done:"Pengukuran selesai",failed:"Pengukuran gagal",interrupted:"Pengukuran terhenti saat server dimulai ulang"};
    el("run-status").textContent = job ? states[job.State] + (running ? " · " + job.Progress + "%" : "") : "Belum ada benchmark.";
    el("analytics-error").textContent = "";
    if (running) setTimeout(refresh, 1200);
  } catch (error) { el("analytics-error").textContent = error.message + " Muat ulang untuk mencoba lagi."; }
}
refresh();
