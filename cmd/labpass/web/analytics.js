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
const colors = {"aes-gcm":"#246acc","des-cbc":"#ca521c",rc4:"#008963","aes-cbc":"#997000"};
const seriesLabels = {"aes-gcm":"AES-256-GCM","des-cbc":"DES-CBC + HMAC",rc4:"RC4-drop3072 + HMAC","aes-cbc":"AES-256-CBC + HMAC (kontrol)"};
function svgNode(parent, tag, attrs, text) {
  const node = document.createElementNS("http://www.w3.org/2000/svg",tag);
  for (const [key,value] of Object.entries(attrs)) node.setAttribute(key,value);
  if (text !== undefined) node.textContent = text;
  parent.append(node);
  return node;
}
function throughputCharts(rows, sizes) {
  const target = el("chart"), legend = el("legend");
  target.replaceChildren();
  legend.replaceChildren();
  for (const [key,label] of Object.entries(seriesLabels)) {
    const entry = document.createElement("span");
    entry.style.borderColor = colors[key];
    entry.textContent = label;
    legend.append(entry);
  }
  const peak = Math.max(1,...rows.map(r => r.FastestMiBPerSecond || r.MiBPerSecond));
  const unit = 10 ** Math.floor(Math.log10(peak));
  const ceiling = Math.ceil(peak/unit)*unit;
  const x = size => 65 + sizes.indexOf(size)*375/Math.max(1,sizes.length-1);
  const y = rate => 205 - rate*170/ceiling;
  for (const [op,label] of [["encrypt","Enkripsi"],["decrypt","Dekripsi"]]) {
    const panel = document.createElement("div");
    target.append(panel);
    const title = document.createElement("h3");
    title.textContent = label;
    panel.append(title);
    const svg = svgNode(panel,"svg",{viewBox:"0 0 475 255",role:"img","aria-label":label+" menurut ukuran berkas, dalam MiB/s"});
    svgNode(svg,"text",{x:4,y:18},"MiB/s");
    for(let i=0;i<=4;i++) {
      const tick = ceiling*i/4;
      svgNode(svg,"line",{x1:58,x2:443,y1:y(tick),y2:y(tick),stroke:"#d6dfda"});
      svgNode(svg,"text",{x:52,y:y(tick)+4,"text-anchor":"end"},fmt(tick));
    }
    for(const size of sizes) svgNode(svg,"text",{x:x(size),y:225,"text-anchor":"middle"},bytes(size));
    svgNode(svg,"text",{x:250,y:249,"text-anchor":"middle"},"Ukuran berkas");
    for(const [key,color] of Object.entries(colors)) {
      const points = rows.filter(r => r.Operation===op && r.Cipher===key && r.MiBPerSecond>0).sort((a,b)=>a.Bytes-b.Bytes);
      svgNode(svg,"polyline",{points:points.map(r=>x(r.Bytes)+","+y(r.MiBPerSecond)).join(" "),fill:"none",stroke:color,"stroke-width":2.5,"stroke-dasharray":key==="aes-cbc"?"6 4":"none"});
      for(const r of points) {
        const px=x(r.Bytes);
        if(r.SlowestMiBPerSecond>0 && r.FastestMiBPerSecond>0) {
          const low=y(r.SlowestMiBPerSecond),high=y(r.FastestMiBPerSecond);
          svgNode(svg,"path",{d:"M"+px+" "+low+"V"+high+" m-4 0h8 M"+(px-4)+" "+low+"h8",stroke:color,fill:"none"});
        }
        const dot=svgNode(svg,"circle",{cx:px,cy:y(r.MiBPerSecond),r:3.5,fill:color});
        svgNode(dot,"title",{},seriesLabels[key]+" · "+bytes(r.Bytes)+" · "+fmt(r.MiBPerSecond)+" MiB/s");
      }
    }
  }
  el("range-note").textContent=rows.some(r=>!r.FastestMiBPerSecond)?"Hasil lama hanya menyimpan median. Jalankan benchmark lagi untuk melihat rentang pengulangan.":"";
}
let lastID = 0;
function results(last) {
  if (!last?.Result || lastID === last.ID) return;
  lastID = last.ID;
  el("results").hidden = false;
  const result = last.Result;
  el("run-meta").textContent = new Date(last.Finished).toLocaleString("id-ID") + " Â· " + (last.Mode === "quick" ? "Cepat" : "Lengkap") + " Â· median " + result.Samples + " pengulangan";
  const cipherRows = result.Rows.filter(r => ["encrypt","decrypt"].includes(r.Operation));
  const sizes = [...new Set(cipherRows.map(r => r.Bytes))].sort((a,b)=>a-b);
  throughputCharts(cipherRows,sizes);
  el("size").replaceChildren(...sizes.map(s => new Option(bytes(s), s)));
  function draw() {
    const size = Number(el("size").value);
    const rows = result.Rows.filter(r => r.Bytes === size);
    const enc = rows.filter(r => r.Operation === "encrypt");
    const fastest = op => rows.filter(r=>r.Operation===op && r.Cipher!=="aes-cbc" && r.MiBPerSecond>0).sort((a,b)=>b.MiBPerSecond-a.MiBPerSecond)[0];
    const describe = op => {const r=fastest(op); return r ? names[r.Cipher]+" ("+fmt(r.MiBPerSecond)+" MiB/s)" : "belum terukur";};
    el("winner").textContent="Tercepat di antara tiga algoritma aplikasi pada "+bytes(size)+": enkripsi "+describe("encrypt")+", dekripsi "+describe("decrypt")+".";
    table(el("cipher-table"), ["Algoritma","Enkripsi (MiB/s)","Dekripsi (MiB/s)","Tambahan ukuran"], enc.map(r => [names[r.Cipher],fmt(r.MiBPerSecond),fmt(rows.find(d => d.Cipher === r.Cipher && d.Operation === "decrypt").MiBPerSecond),bytes(r.Overhead)]));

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
    el("run-status").textContent = job ? states[job.State] + (running ? " Â· " + job.Progress + "%" : "") : "Belum ada benchmark.";
    el("analytics-error").textContent = "";
    if (running) setTimeout(refresh, 1200);
  } catch (error) { el("analytics-error").textContent = error.message + " Muat ulang untuk mencoba lagi."; }
}
refresh();
