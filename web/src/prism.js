// The terminal's background: Pink Floyd's Dark Side of the Moon prism drawn in
// ASCII, live. A wireframe prism turns slowly; a white beam goes in and a
// rainbow comes out; small shapes drift around, stars twinkle, and the prism is
// reflected faintly below. It draws on a canvas behind the (translucent)
// terminal, at a low frame rate, and stops while it can't be seen; then it goes
// on from where it was.

const RAMP = " .,:;i!|+=*#%&@";
const DENSE = "$8%B@&#0$8%";
const STARS = [".", "+", "·", "*"];
const BANDS = [[255, 72, 72], [255, 150, 60], [255, 226, 80], [90, 220, 110], [80, 150, 255], [170, 110, 255]];

export function startPrism(canvas, { fps = () => 20, cellW = 8, cellH = 14 } = {}) {
  const ctx = canvas.getContext("2d", { alpha: true });
  let cols = 0, rows = 0, bright, colR, colG, colB, glyph, seed, stars = [], timer = 0, raf = 0, running = false, t = 0, last = 0;
  const shapes = Array.from({ length: 8 }, (_, i) => ({
    kind: i % 3, // tetra, cube, little prism
    orbit: 3.2 + (i % 4) * 0.7, phase: (i / 8) * Math.PI * 2, height: ((i * 37) % 7) / 3.5 - 1, speed: 0.05 + (i % 3) * 0.02,
    spin: 0.4 + (i % 5) * 0.15, size: 0.28 + (i % 3) * 0.08,
    color: [[255, 150, 200], [150, 220, 255], [255, 220, 140], [180, 255, 170], [210, 170, 255], [255, 170, 150], [140, 255, 230], [255, 255, 255]][i],
  }));

  function resize() {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (!w || !h) return false;
    const pw = Math.round(w * dpr), ph = Math.round(h * dpr);
    if (bright && canvas.width === pw && canvas.height === ph) return false; // hidden and shown again: the same picture goes on
    canvas.width = pw; canvas.height = ph;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    cols = Math.ceil(w / cellW); rows = Math.ceil(h / cellH);
    const n = cols * rows;
    bright = new Float32Array(n); colR = new Float32Array(n); colG = new Float32Array(n); colB = new Float32Array(n);
    glyph = new Array(n); seed = new Uint8Array(n);
    for (let i = 0; i < n; i++) seed[i] = (Math.random() * 255) | 0;
    stars = Array.from({ length: Math.round(n / 90) }, () => ({ x: (Math.random() * cols) | 0, y: (Math.random() * rows) | 0, p: Math.random() * 6, s: 0.5 + Math.random() * 1.5 }));
    return true;
  }

  // ---- 3D ----
  let rot; // the prism's rotation this frame
  const cam = { dist: 7, f: 1 };
  function rotation(yaw, pitch, roll = 0) {
    const cy = Math.cos(yaw), sy = Math.sin(yaw), cp = Math.cos(pitch), sp = Math.sin(pitch), cr = Math.cos(roll), sr = Math.sin(roll);
    return (p) => {
      let x = p[0] * cr - p[1] * sr, y = p[0] * sr + p[1] * cr, z = p[2];
      [x, z] = [x * cy + z * sy, -x * sy + z * cy];
      [y, z] = [y * cp - z * sp, y * sp + z * cp];
      return [x, y, z];
    };
  }
  function project(p) {
    const s = (cam.f * Math.min(cols * cellW, rows * cellH * 1.6) * 0.42) / (p[2] + cam.dist);
    return [cols / 2 + (p[0] * s) / cellW, rows * 0.46 - (p[1] * s) / cellH, p[2]];
  }

  // ---- drawing into cells ----
  function put(x, y, b, rgb, ch) {
    x |= 0; y |= 0;
    if (x < 0 || y < 0 || x >= cols || y >= rows || b <= 0) return;
    const i = y * cols + x;
    if (b < bright[i] && !ch) return;
    if (ch && glyph[i] && b < bright[i]) return;
    bright[i] = Math.max(bright[i], b);
    colR[i] = rgb[0]; colG[i] = rgb[1]; colB[i] = rgb[2];
    if (ch) glyph[i] = ch;
  }
  function edgeChar(dx, dy) {
    const a = Math.atan2(-dy * cellH, dx * cellW); // screen angle, y up
    const d = ((a * 180) / Math.PI + 180) % 180;
    return d < 22 || d >= 158 ? "_" : d < 68 ? "/" : d < 112 ? "|" : "\\";
  }
  function line(a, b, bri, rgb, width = 0, chars) {
    const dx = b[0] - a[0], dy = b[1] - a[1];
    const n = Math.max(Math.abs(dx), Math.abs(dy) * 1.0, 1) * 1.6;
    const ch = chars ? null : edgeChar(dx, dy);
    for (let k = 0; k <= n; k++) {
      const x = a[0] + (dx * k) / n, y = a[1] + (dy * k) / n;
      for (let w = -width; w <= width; w++) {
        const yy = y + w, xx = x;
        const i = ((yy | 0) * cols + (xx | 0));
        const c = chars ? chars[(seed[i] + k) % chars.length] : ch;
        put(xx, yy, bri * (1 - Math.abs(w) / (width + 1) * 0.4), rgb, c);
      }
    }
  }
  function tri(a, b, c, bri, rgb) {
    const minX = Math.max(0, Math.floor(Math.min(a[0], b[0], c[0]))), maxX = Math.min(cols - 1, Math.ceil(Math.max(a[0], b[0], c[0])));
    const minY = Math.max(0, Math.floor(Math.min(a[1], b[1], c[1]))), maxY = Math.min(rows - 1, Math.ceil(Math.max(a[1], b[1], c[1])));
    const area = (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0]);
    if (Math.abs(area) < 0.5) return;
    for (let y = minY; y <= maxY; y++) for (let x = minX; x <= maxX; x++) {
      const px = x + 0.5, py = y + 0.5;
      const w0 = ((b[0] - px) * (c[1] - py) - (b[1] - py) * (c[0] - px)) / area;
      const w1 = ((c[0] - px) * (a[1] - py) - (c[1] - py) * (a[0] - px)) / area;
      const w2 = 1 - w0 - w1;
      if (w0 < 0 || w1 < 0 || w2 < 0) continue;
      const i = y * cols + x;
      const n = bri * (0.55 + (seed[i] % 100) / 220);
      put(x, y, n, rgb);
    }
  }

  // The prism: an equilateral triangle extruded along z.
  const R = 1.35, D = 0.85;
  const triPts = [0, 1, 2].map((k) => [R * Math.cos(Math.PI / 2 + (k * 2 * Math.PI) / 3), R * Math.sin(Math.PI / 2 + (k * 2 * Math.PI) / 3) - 0.2]);
  const prism = [...triPts.map(([x, y]) => [x, y, D]), ...triPts.map(([x, y]) => [x, y, -D])];
  const pEdges = [[0, 1], [1, 2], [2, 0], [3, 4], [4, 5], [5, 3], [0, 3], [1, 4], [2, 5]];
  const pFaces = [[0, 1, 2], [5, 4, 3], [0, 3, 4, 1], [1, 4, 5, 2], [2, 5, 3, 0]];

  function drawSolid(pts3, edges, faces, rgb, bri, mirror) {
    const P = pts3.map((p) => {
      let q = p;
      if (mirror) q = [p[0], -3.2 - p[1], p[2]];
      return project(q);
    });
    const k = mirror ? 0.22 : 1;
    for (const f of faces) {
      const a = pts3[f[0]], b = pts3[f[1]], c = pts3[f[2]];
      const nx = (b[1] - a[1]) * (c[2] - a[2]) - (b[2] - a[2]) * (c[1] - a[1]);
      const ny = (b[2] - a[2]) * (c[0] - a[0]) - (b[0] - a[0]) * (c[2] - a[2]);
      const nz = (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0]);
      const len = Math.hypot(nx, ny, nz) || 1;
      const light = Math.max(0.12, (nx * -0.4 + ny * 0.6 + nz * -0.7) / len);
      const shade = bri * 0.32 * light * k;
      tri(P[f[0]], P[f[1]], P[f[2]], shade, rgb);
      if (f.length === 4) tri(P[f[0]], P[f[2]], P[f[3]], shade, rgb);
    }
    for (const [i, j] of edges) line(P[i], P[j], bri * k, rgb);
  }

  function centroid(ids, pts) {
    const s = [0, 0, 0];
    for (const i of ids) { s[0] += pts[i][0]; s[1] += pts[i][1]; s[2] += pts[i][2]; }
    return s.map((v) => v / ids.length);
  }

  function frame() {
    if (!bright || canvas.clientWidth / cellW > cols + 1 || canvas.clientHeight / cellH > rows + 1) resize();
    if (!bright) return; // not laid out yet
    bright.fill(0); glyph.fill(undefined);

    // stars
    for (const s of stars) {
      const b = 0.25 + 0.75 * Math.max(0, Math.sin(t * s.s + s.p));
      put(s.x, s.y, b * 0.7, [255, 255, 255], STARS[(s.p * 10) % 4 | 0]);
    }

    const turn = rotation(t * 0.22, 0.32 + Math.sin(t * 0.17) * 0.12, Math.sin(t * 0.11) * 0.05);
    const pts = prism.map(turn);

    // The white beam enters the side face that looks left and the spectrum
    // leaves the one that looks right, fanning out toward the right edge.
    const sides = [2, 3, 4].map((f) => project(centroid(pFaces[f], pts)));
    sides.sort((a, b) => a[0] - b[0]);
    const pin = sides[0], pout = sides[2];
    line([-2, pin[1] - rows * 0.12], pin, 0.6, [235, 235, 235], 0, "=-~=");
    const reach = cols - pout[0] + 4;
    BANDS.forEach((rgb, k) => {
      const off = k - (BANDS.length - 1) / 2;
      const start = [pout[0], pout[1] + off * 0.5];
      const end = [pout[0] + reach, pout[1] + rows * 0.16 + off * (1.2 + rows * 0.03)];
      line(start, end, 0.95, rgb, 1, DENSE);
    });

    // reflection, then the prism
    drawSolid(pts, pEdges, pFaces, [235, 235, 240], 1, true);
    drawSolid(pts, pEdges, pFaces, [240, 240, 245], 1, false);

    // drifting shapes
    for (const s of shapes) {
      const a = s.phase + t * s.speed;
      const c = [Math.cos(a) * s.orbit * 1.35, s.height + Math.sin(t * 0.3 + s.phase) * 0.3, Math.sin(a) * s.orbit * 0.6];
      const spin = rotation(t * s.spin, t * s.spin * 0.7, s.phase);
      let verts, edges;
      if (s.kind === 0) { verts = [[1, 1, 1], [-1, -1, 1], [-1, 1, -1], [1, -1, -1]]; edges = [[0, 1], [0, 2], [0, 3], [1, 2], [1, 3], [2, 3]]; }
      else if (s.kind === 1) { verts = [[-1, -1, -1], [1, -1, -1], [1, 1, -1], [-1, 1, -1], [-1, -1, 1], [1, -1, 1], [1, 1, 1], [-1, 1, 1]]; edges = [[0, 1], [1, 2], [2, 3], [3, 0], [4, 5], [5, 6], [6, 7], [7, 4], [0, 4], [1, 5], [2, 6], [3, 7]]; }
      else { verts = [...[0, 1, 2].map((k) => [Math.cos(k * 2.094), Math.sin(k * 2.094), 0.6]), ...[0, 1, 2].map((k) => [Math.cos(k * 2.094), Math.sin(k * 2.094), -0.6])]; edges = pEdges; }
      const P = verts.map((v) => spin(v.map((q) => q * s.size))).map((v) => project([v[0] + c[0], v[1] + c[1], v[2] + c[2]]));
      const depth = 0.45 + 0.55 * (1 - (c[2] + 3) / 6);
      for (const [i, j] of edges) line(P[i], P[j], 0.75 * depth, s.color);
    }

    // paint
    ctx.clearRect(0, 0, cols * cellW, rows * cellH);
    ctx.font = `${cellH - 3}px "Cascadia Mono", Consolas, monospace`;
    ctx.textBaseline = "top";
    let last = "";
    for (let y = 0; y < rows; y++) for (let x = 0; x < cols; x++) {
      const i = y * cols + x, b = bright[i];
      if (b < 0.05) continue;
      const ch = glyph[i] || RAMP[Math.min(RAMP.length - 1, Math.max(1, (b * (RAMP.length - 1)) | 0))];
      const k = 0.35 + 0.65 * Math.min(1, b);
      const style = `rgb(${(colR[i] * k) | 0},${(colG[i] * k) | 0},${(colB[i] * k) | 0})`;
      if (style !== last) { ctx.fillStyle = style; last = style; }
      ctx.fillText(ch, x * cellW, y * cellH);
    }
  }

  function loop() {
    if (!running) return;
    const now = performance.now();
    if (!document.hidden && canvas.offsetParent) { t += Math.min(now - last, 200) / 1000; frame(); } // time not seen does not count
    last = now;
    timer = setTimeout(() => { raf = requestAnimationFrame(loop); }, 1000 / fps());
  }

  const ro = new ResizeObserver(() => { if (resize() && running) frame(); }); // a new size empties the canvas
  ro.observe(canvas);
  resize();
  return {
    start() { if (!running) { running = true; last = performance.now(); loop(); } },
    stop() { running = false; clearTimeout(timer); cancelAnimationFrame(raf); },
    get running() { return running; },
  };
}
