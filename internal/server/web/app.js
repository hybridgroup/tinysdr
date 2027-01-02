'use strict';

const $ = id => document.getElementById(id);
const controls = $('controls');
const spectrum = $('spectrum');
const waterfall = $('waterfall');

const LEFT = 44; // room for the dBFS labels, in CSS pixels
const BOTTOM = 22; // room for the MHz labels
const HISTORY = 1024; // rows that the waterfall keeps
const ROW = 2; // height of a row in CSS pixels

const COLORS = {surface: '#191919', grid: '#2c2c2c', text: '#9c9c9c', live: '#338ced', max: '#e76624'};
// One hue from the surface to light blue.
const RAMP = ['#191919', '#0e3d7e', '#1757ac', '#257de0', '#6aabf1', '#cce3fd'];

let state = null; // from the server
let frame = null; // the newest spectrum
let trace = null; // averaged power
let held = null; // maximum power
let view = null; // visible part as {low, high} in MHz, null is all of it
let hover = null; // pointer as {x, y} on the plots
let dragging = null;
let editing = false; // a slider moves, so the state must not change it
let arrivals = [];

const display = Object.assign(
  {auto: true, floor: -100, range: 80, average: 0.5, hold: false},
  JSON.parse(localStorage.getItem('tinysdr') || '{}'));

// Connection

function listen() {
  const events = new EventSource('api/events');
  events.addEventListener('state', e => { state = JSON.parse(e.data); showState(); });
  events.addEventListener('frame', e => receive(JSON.parse(e.data)));
  events.onerror = () => {
    state = null;
    setStatus('off', 'The tinysdr server does not answer');
    setEnabled(false);
  };
}

async function change(settings) {
  try {
    const reply = await fetch('api/settings', {
      method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(settings),
    });
    if (!reply.ok) throw new Error(await reply.text());
    showMessage('');
  } catch (err) {
    showMessage(err.message);
    if (state) showState();
  }
}

function showMessage(text) {
  $('message').hidden = !text;
  $('message').textContent = text;
}

function setStatus(kind, text) {
  $('status').className = kind;
  $('status').textContent = text;
}

// Controls

function setEnabled(on) {
  $('receiver').disabled = !on;
  $('save').disabled = !on;
}

function setOptions(select, options) {
  const old = [...select.options].map(o => o.value).join();
  if (old === options.map(o => String(o.value)).join()) return;
  select.replaceChildren(...options.map(o => new Option(o.label, o.value)));
}

function showState() {
  const {device, settings, error} = state;
  if (!device) {
    setStatus('off', 'No receiver: ' + error);
    setEnabled(false);
    return;
  }
  if (error) setStatus('off', error);
  else if (settings.paused) setStatus('', 'Paused');
  else setStatus('on', 'Receiving');
  const build = device.build;
  $('device').textContent = `${device.family} · ${build.profile} ${build.revision.slice(0, 8)} ${build.build_date}`;
  setEnabled(true);
  if (editing) return;

  const c = controls.elements;
  for (const o of c.mode.options) o.disabled = !device.modes.includes(o.value);
  for (const o of c.bins.options) o.disabled = settings.mode === 'spectrum' && o.value > 2048;
  setOptions(c.rate, device.limits.rates.map(hz => ({value: hz, label: `${+(hz / 1e6).toFixed(2)} MS/s`})));
  setOptions(c.bits, device.limits.bits.map(bits => ({value: bits, label: bits})));
  for (const name of ['mode', 'rate', 'bits', 'streamBits', 'decimation', 'bins', 'peak']) {
    c[name].value = String(settings[name]);
  }
  if (document.activeElement !== c.freq) c.freq.value = settings.freq;
  c.freq.min = device.minMHz;
  c.freq.max = device.maxMHz;

  const auto = settings.gain < 0;
  $('agc').checked = auto;
  [c.gain.min, c.gain.max] = device.limits.gain;
  c.gain.disabled = auto;
  if (!auto) c.gain.value = settings.gain;
  $('gainValue').textContent = auto ? 'auto' : settings.gain;

  const band = device.limits.bandwidth;
  const widest = settings.bandwidth === 0;
  $('widest').checked = widest;
  $('widest').disabled = !band;
  c.bandwidth.disabled = widest || !band;
  if (band) {
    [c.bandwidth.min, c.bandwidth.max] = band;
    c.bandwidth.value = widest ? band[1] : settings.bandwidth;
  }
  $('bandwidthValue').textContent = widest ? 'widest' : settings.bandwidth + ' MHz';

  for (const el of document.querySelectorAll('[data-mode]')) {
    el.hidden = !el.dataset.mode.split(' ').includes(settings.mode);
  }
  $('pause').textContent = settings.paused ? 'Resume' : 'Pause';
  showPresets(device, settings.freq);
}

function channels(first, last, step, mhz) {
  const list = [];
  for (let n = first; n <= last; n += step) list.push([n, mhz(n)]);
  return list;
}

function showPresets(device, freq) {
  const select = $('preset');
  if (select.dataset.family !== device.family) {
    select.dataset.family = device.family;
    const groups = [
      ['WiFi', [...channels(1, 13, 1, n => 2407 + 5 * n), [14, 2484]]],
      ['Zigbee and Thread', channels(11, 26, 1, n => 2405 + 5 * (n - 11))],
      ['Bluetooth LE advertising', [[37, 2402], [38, 2426], [39, 2480]]],
    ];
    if (device.family === 'C5SDR') {
      const five = n => 5000 + 5 * n;
      groups.push(['WiFi 5 GHz', [...channels(36, 64, 4, five), ...channels(100, 144, 4, five), ...channels(149, 177, 4, five)]]);
    }
    select.replaceChildren(new Option('Select a channel', ''), ...groups.map(([label, list]) => {
      const group = document.createElement('optgroup');
      group.label = label;
      group.append(...list.map(([n, mhz]) => new Option(`${n} · ${mhz} MHz`, mhz)));
      return group;
    }));
  }
  if (Number(select.value) !== freq) select.value = '';
}

controls.addEventListener('submit', e => e.preventDefault());
controls.addEventListener('input', e => {
  if (e.target.name !== 'gain' && e.target.name !== 'bandwidth') return;
  editing = true;
  $(e.target.name + 'Value').textContent = e.target.value + (e.target.name === 'bandwidth' ? ' MHz' : '');
});
controls.addEventListener('change', e => {
  const {name, value} = e.target;
  editing = false;
  if (!name) return;
  if (name === 'freq' && !e.target.reportValidity()) return;
  if (name === 'mode') change({mode: value});
  else if (name === 'peak') change({peak: value === 'true'});
  else change({[name]: Number(value)});
});
$('preset').addEventListener('change', e => { if (e.target.value) change({freq: Number(e.target.value)}); });
$('agc').addEventListener('change', e => change({gain: e.target.checked ? -1 : Number(controls.elements.gain.value)}));
$('widest').addEventListener('change', e => {
  change({bandwidth: e.target.checked ? 0 : state.device.limits.bandwidth[3]});
});
$('pause').addEventListener('click', () => change({paused: !state.settings.paused}));
$('clear').addEventListener('click', clearTraces);
$('full').addEventListener('click', () => { view = null; draw(); });

for (const id of ['auto', 'floor', 'range', 'average', 'hold']) {
  const el = $(id);
  const key = el.type === 'checkbox' ? 'checked' : 'value';
  el[key] = display[id];
  el.addEventListener('input', () => {
    display[id] = key === 'checked' ? el.checked : Number(el.value);
    if (id === 'hold') held = null;
    localStorage.setItem('tinysdr', JSON.stringify(display));
    showDisplay();
    draw();
  });
}

function showDisplay() {
  for (const id of ['floor', 'range']) {
    const value = Math.round(display[id]);
    $(id).disabled = display.auto;
    $(id).value = value;
    $(id + 'Value').textContent = value + (id === 'floor' ? ' dBFS' : ' dB');
  }
  $('legend').hidden = !display.hold;
}

for (const button of document.querySelectorAll('[data-save]')) {
  button.addEventListener('click', async () => {
    const label = button.textContent;
    let url = button.dataset.save;
    if (url.includes('capture') && state.settings.mode === 'stream') url += '&seconds=' + Number($('seconds').value);
    button.disabled = true;
    button.textContent = 'Saving';
    try {
      const reply = await fetch(url);
      if (!reply.ok) throw new Error(await reply.text());
      const name = reply.headers.get('Content-Disposition').match(/filename="(.+)"/)[1];
      const link = document.createElement('a');
      link.href = URL.createObjectURL(await reply.blob());
      link.download = name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 10000);
      showMessage('');
    } catch (err) {
      showMessage('Not saved. ' + err.message);
    }
    button.disabled = false;
    button.textContent = label;
  });
}

// Data

const rows = document.createElement('canvas'); // the waterfall, one pixel for each bin
const rowsContext = rows.getContext('2d');
let rowNext = HISTORY; // rows are written from the bottom up
let rowCount = 0;

const palette = new Uint8ClampedArray(256 * 4);
for (let i = 0; i < 256; i++) {
  const at = i / 255 * (RAMP.length - 1);
  const k = Math.min(Math.floor(at), RAMP.length - 2);
  for (let c = 0; c < 3; c++) {
    const a = parseInt(RAMP[k].slice(1 + 2 * c, 3 + 2 * c), 16);
    const b = parseInt(RAMP[k + 1].slice(1 + 2 * c, 3 + 2 * c), 16);
    palette[4 * i + c] = a + (b - a) * (at - k);
  }
  palette[4 * i + 3] = 255;
}

function clearTraces() {
  trace = null;
  held = null;
  rowCount = 0;
  draw();
}

function receive(f) {
  const power = Float32Array.from(f.power, p => p / 10);
  const bins = power.length;
  const old = frame;
  frame = {center: f.center, rate: f.rate, lost: f.lost, bins};
  if (!old || old.bins !== bins || old.rate !== f.rate || old.center !== f.center) {
    if (view && old && old.rate === f.rate) {
      view = {low: view.low + f.center - old.center, high: view.high + f.center - old.center};
    } else {
      view = null;
    }
    rows.width = bins;
    rows.height = HISTORY;
    clearTraces();
  }

  if (!trace) {
    trace = power.slice();
  } else {
    // Average the power, not the decibels.
    const a = display.average;
    for (let i = 0; i < bins; i++) {
      trace[i] = 10 * Math.log10(a * 10 ** (trace[i] / 10) + (1 - a) * 10 ** (power[i] / 10));
    }
  }
  if (display.hold) {
    if (!held) held = power.slice();
    for (let i = 0; i < bins; i++) held[i] = Math.max(held[i], power[i]);
  }
  if (display.auto) autoScale();

  const image = rowsContext.createImageData(bins, 1);
  for (let i = 0; i < bins; i++) {
    const level = Math.max(0, Math.min(255, Math.round((power[i] - display.floor) / display.range * 255)));
    for (let c = 0; c < 4; c++) image.data[4 * i + c] = palette[4 * level + c];
  }
  rowNext = (rowNext || HISTORY) - 1;
  rowCount = Math.min(rowCount + 1, HISTORY);
  rowsContext.putImageData(image, 0, rowNext);

  const now = performance.now();
  arrivals.push(now);
  arrivals = arrivals.filter(t => now - t < 2000);
  draw();
}

function autoScale() {
  const sorted = trace.slice().sort();
  const floor = Math.max(-140, sorted[Math.floor(sorted.length * 0.3)] - 3);
  const top = (display.hold && held || trace).reduce((a, b) => Math.max(a, b));
  const range = Math.max(40, top - floor + 8);
  // Move slowly, so the colors of the waterfall stay comparable.
  const step = rowCount === 0 ? 1 : 0.05;
  display.floor += (floor - display.floor) * step;
  display.range += (range - display.range) * step;
  showDisplay();
}

// Plots

const mhzAt = i => frame.center + (i - frame.bins / 2) * frame.rate / frame.bins / 1e6;
const binAt = mhz => (mhz - frame.center) * 1e6 * frame.bins / frame.rate + frame.bins / 2;

function span() {
  const half = frame.rate / 2e6;
  return view || {low: frame.center - half, high: frame.center + half};
}

function prepare(canvas) {
  const scale = devicePixelRatio;
  const w = canvas.clientWidth, h = canvas.clientHeight;
  if (canvas.width !== Math.round(w * scale) || canvas.height !== Math.round(h * scale)) {
    canvas.width = Math.round(w * scale);
    canvas.height = Math.round(h * scale);
  }
  const g = canvas.getContext('2d');
  g.setTransform(scale, 0, 0, scale, 0, 0);
  g.clearRect(0, 0, w, h);
  return {g, w, h};
}

// ticks returns round values from low to high, about count of them.
function ticks(low, high, count) {
  const raw = (high - low) / count;
  const ten = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 5, 10].map(k => k * ten).find(s => s >= raw);
  const digits = Math.max(0, -Math.floor(Math.log10(step) + 1e-9));
  const list = [];
  for (let k = Math.ceil(low / step - 1e-9); k * step <= high + 1e-9; k++) {
    list.push({value: k * step, label: (k * step).toFixed(digits)});
  }
  return list;
}

let drawing = false;
function draw() {
  if (drawing) return;
  drawing = true;
  requestAnimationFrame(() => { drawing = false; render(); });
}

function render() {
  const a = prepare(spectrum);
  const b = prepare(waterfall);
  if (!frame || !trace) return;
  const {low, high} = span();
  const width = a.w - LEFT, height = a.h - BOTTOM;
  const x = mhz => LEFT + (mhz - low) / (high - low) * width;
  const y = db => height - (db - display.floor) / display.range * height;
  const g = a.g;

  g.font = '12px system-ui, sans-serif';
  g.fillStyle = COLORS.text;
  g.strokeStyle = COLORS.grid;
  g.lineWidth = 1;
  g.beginPath();
  g.textAlign = 'right';
  g.textBaseline = 'middle';
  for (const t of ticks(display.floor, display.floor + display.range, height / 40)) {
    const at = Math.round(y(t.value)) + 0.5;
    g.moveTo(LEFT, at);
    g.lineTo(a.w, at);
    if (at > 24 && at < height - 4) g.fillText(t.label, LEFT - 6, at);
  }
  g.textAlign = 'center';
  g.textBaseline = 'top';
  for (const t of ticks(low, high, width / 90)) {
    const at = Math.round(x(t.value)) + 0.5;
    g.moveTo(at, 0);
    g.lineTo(at, height);
    if (at > LEFT + 20 && at < a.w - 24) g.fillText(t.label, at, height + 5);
  }
  g.stroke();
  g.textAlign = 'left';
  g.textBaseline = 'top';
  g.fillText('dBFS', 4, 4);
  g.fillText('MHz', 4, height + 5);

  g.save();
  g.beginPath();
  g.rect(LEFT, 0, width, height);
  g.clip();
  if (display.hold && held) line(g, held, x, y, COLORS.max, 1.5);
  line(g, trace, x, y, COLORS.live, 1.5);
  g.restore();

  // Draw the two parts of the waterfall, the newest row first.
  const first = Math.max(0, binAt(low) + 0.5), last = Math.min(frame.bins, binAt(high) + 0.5);
  const left = x(mhzAt(first - 0.5)), right = x(mhzAt(last - 0.5));
  let top = 0;
  for (const [from, count] of [[rowNext, Math.min(rowCount, HISTORY - rowNext)], [0, Math.max(0, rowCount - (HISTORY - rowNext))]]) {
    if (count > 0) b.g.drawImage(rows, first, from, last - first, count, left, top, right - left, count * ROW);
    top += count * ROW;
  }

  showStats(low, high);
  showTip(a, b, x);
}

// line shows the strongest bin of each pixel column, so narrow peaks stay visible.
function line(g, power, x, y, color, width) {
  const first = Math.max(0, Math.floor(binAt(span().low)) - 1);
  const last = Math.min(frame.bins - 1, Math.ceil(binAt(span().high)) + 1);
  g.beginPath();
  let column = null, best = -Infinity;
  for (let i = first; i <= last; i++) {
    const at = Math.round(x(mhzAt(i)));
    if (column !== null && at !== column) {
      g.lineTo(column, y(best));
      best = -Infinity;
    }
    column = at;
    best = Math.max(best, power[i]);
  }
  if (column !== null) g.lineTo(column, y(best));
  g.strokeStyle = color;
  g.lineWidth = width;
  g.lineJoin = 'round';
  g.stroke();
}

const formatHz = hz => hz >= 1e6 ? `${+(hz / 1e6).toFixed(3)} MHz` : hz >= 1e3 ? `${+(hz / 1e3).toFixed(2)} kHz` : `${+hz.toFixed(1)} Hz`;
// A bin in a stream is much narrower than in a burst.
const formatMHz = mhz => mhz.toFixed(frame.rate < 1e6 ? 4 : 2) + ' MHz';

function showStats(low, high) {
  const stream = frame.rate < 1e6;
  const center = frame.bins / 2;
  let best = -1;
  for (let i = Math.max(0, Math.ceil(binAt(low))); i < frame.bins && i <= binAt(high); i++) {
    // The receiver can have a false peak at its own frequency.
    if (!stream && Math.abs(i - center) <= 1) continue;
    if (best < 0 || trace[i] > trace[best]) best = i;
  }
  $('peak').textContent = best < 0 ? '–' : `${formatMHz(mhzAt(best))}, ${trace[best].toFixed(1)} dBFS`;
  $('span').textContent = formatHz((high - low) * 1e6);
  // A Hann window is 1.44 bins wide at -3 dB.
  $('resolution').textContent = formatHz(1.44 * frame.rate / frame.bins);
  const time = arrivals.length > 1 ? (arrivals[arrivals.length - 1] - arrivals[0]) / 1000 : 0;
  $('fps').textContent = time ? `${((arrivals.length - 1) / time).toFixed(1)} per second` : '–';
  $('lostBox').hidden = !stream;
  $('lost').textContent = frame.lost;
}

function showTip(a, b, x) {
  const tip = $('tip');
  tip.hidden = !hover || hover.x < LEFT || !!dragging;
  if (tip.hidden) return;
  const {low, high} = span();
  const mhz = low + (hover.x - LEFT) / (a.w - LEFT) * (high - low);
  const i = Math.max(0, Math.min(frame.bins - 1, Math.round(binAt(mhz))));
  for (const [g, h] of [[a.g, a.h - BOTTOM], [b.g, b.h]]) {
    g.strokeStyle = COLORS.text;
    g.lineWidth = 1;
    g.beginPath();
    g.moveTo(Math.round(x(mhz)) + 0.5, 0);
    g.lineTo(Math.round(x(mhz)) + 0.5, h);
    g.stroke();
  }
  let text = `${formatMHz(mhzAt(i))}  ${trace[i].toFixed(1)} dBFS`;
  if (display.hold && held) text += `, max ${held[i].toFixed(1)}`;
  tip.textContent = text;
  const room = hover.x + tip.offsetWidth + 16 < a.w;
  tip.style.left = (room ? hover.x + 12 : hover.x - tip.offsetWidth - 12) + 'px';
  tip.style.top = Math.max(0, hover.y - 32) + 'px';
}

// Pointer

const plots = $('plots');

function setView(low, high) {
  const half = frame.rate / 2e6;
  const width = Math.max(high - low, 16 * frame.rate / frame.bins / 1e6);
  if (width >= 2 * half) {
    view = null;
  } else {
    low = Math.max(frame.center - half, Math.min(frame.center + half - width, low));
    view = {low, high: low + width};
  }
  draw();
}

function place(e) {
  const box = plots.getBoundingClientRect();
  return {x: e.clientX - box.left, y: e.clientY - box.top};
}

const perPixel = () => (span().high - span().low) / (plots.clientWidth - LEFT);

plots.addEventListener('wheel', e => {
  if (!frame) return;
  e.preventDefault();
  const {low, high} = span();
  const at = low + Math.max(0, place(e).x - LEFT) * perPixel();
  const factor = Math.exp(Math.max(-100, Math.min(100, e.deltaY)) * 0.003);
  setView(at - (at - low) * factor, at + (high - at) * factor);
}, {passive: false});

plots.addEventListener('pointerdown', e => {
  if (!frame || e.button !== 0) return;
  plots.setPointerCapture(e.pointerId);
  dragging = {...place(e), ...span(), moved: false};
});
plots.addEventListener('pointermove', e => {
  hover = place(e);
  if (dragging) {
    const dx = hover.x - dragging.x;
    if (Math.abs(dx) > 4) dragging.moved = true;
    if (dragging.moved) {
      const shift = dx * perPixel();
      setView(dragging.low - shift, dragging.high - shift);
    }
  }
  draw();
});
plots.addEventListener('pointerleave', () => { hover = null; draw(); });
plots.addEventListener('pointercancel', () => { dragging = null; });

let tuning = 0;
plots.addEventListener('pointerup', e => {
  const drag = dragging;
  dragging = null;
  clearTimeout(tuning);
  const x = place(e).x;
  if (!drag || drag.moved || x < LEFT) return;
  const mhz = Math.round(span().low + (x - LEFT) * perPixel());
  // Wait, because this can be the start of a double click.
  tuning = setTimeout(() => { if (state && state.device && mhz !== state.settings.freq) change({freq: mhz}); }, 300);
});
plots.addEventListener('dblclick', () => { clearTimeout(tuning); view = null; draw(); });

new ResizeObserver(draw).observe(plots);
showDisplay();
setEnabled(false);
listen();
