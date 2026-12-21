// Grain: small pictures made of thousands of lit specks, drawn from live
// numbers. Three scenes:
//   orbits   one tilted ring per value; the lit part of a ring is its value
//   ridges   a night landscape that breathes, quicker while Mark works
//   streams  the connections board: light around Mark, specks down each wire
// Specks add up in a float buffer, so where many meet it glows. It draws at a
// low frame rate, only while it can be seen, and holds still when motion is off.

const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
const rnd = (seed) => () => ((seed = (seed * 16807) % 2147483647) - 1) / 2147483646;
const gauss = (r) => Math.sqrt(-2 * Math.log(r() || 1e-6)) * Math.cos(6.2832 * r());

const SCENES = {
  orbits: {
    make(r) {
      return Array.from({ length: 4 }, () => Array.from({ length: 5200 }, () => ({ a: r(), off: gauss(r) * 0.055 + (r() < 0.12 ? gauss(r) * 0.09 : 0), y: gauss(r) * 0.03, s: 0.35 + r() * 0.65 })));
    },
    draw(put, w, h, t, parts, o) {
      const rings = o.rings || [], R = Math.min(w * 0.44, h * 0.64), wide = w > 480;
      rings.forEach((ring, i) => {
        const col = rgb(ring.color), tilt = [-0.42, 0.42, 0, 0.9][i % 4], size = 1 - i * 0.07, ct = Math.cos(tilt), st = Math.sin(tilt);
        for (const p of parts[i % 4]) {
          const a = (p.a + t * 0.006 * (i % 2 ? -1 : 1)) % 1, th = (a < 0 ? a + 1 : a) * 6.2832;
          const rr = R * size * (1 + p.off), x0 = Math.cos(th) * rr, z = Math.sin(th), y0 = z * rr * 0.34 + p.y * R;
          // The lit arc starts at the ring's own beginning, whatever its turn.
          const lit = p.a <= ring.value ? 1 : 0.13;
          const x = w / 2 + x0 * ct - y0 * st, y = h / 2 + x0 * st + y0 * ct, b = p.s * lit * (0.55 + 0.45 * z) * 0.8;
          put(x, y, b, col);
          if (wide) { put(x + 1, y, b * 0.6, col); put(x, y + 1, b * 0.6, col); }
        }
      });
    },
  },
  ridges: {
    make(r) {
      return { land: Array.from({ length: 15000 }, () => ({ x: r(), z: r(), s: r(), j: gauss(r) })), sky: Array.from({ length: 2600 }, () => ({ a: gauss(r) * 0.42, d: Math.pow(r(), 0.7), s: r() })) };
    },
    draw(put, w, h, t, parts, o) {
      const lamp = rgb(o.color || "#e8b86a"), cool = [0.78, 0.83, 0.8], sp = o.busy ? 0.5 : 0.12, T = t * sp, lx = (o.at || 0.7) * w;
      const height = (x, z) => Math.sin(x * 5 + z * 7 + T * 0.6) * 0.5 + Math.sin(x * 11 - z * 5 + T * 0.35) * 0.28 + Math.sin(x * 23 + z * 13 - T) * 0.12;
      const ly = h * 0.6;
      for (const p of parts.sky) { // the light, going up from behind the ridges
        const d = p.d * h * 0.85, a = -Math.PI / 2 + p.a * 1.5;
        const f = (d / h + t * (o.busy ? 0.05 : 0.012) * (0.5 + p.s)) % 0.85 * h;
        put(lx + Math.cos(a) * f * 1.25, ly + Math.sin(a) * f, (1 - f / (h * 0.85)) ** 2 * 0.6 * p.s, lamp);
      }
      for (const p of parts.land) {
        const z = p.z * p.z, n = height(p.x, p.z * 3), e = height(p.x + 0.012, p.z * 3) - n;
        const x = p.x * w, y = h * (0.52 + z * 0.5) - n * h * (0.1 + 0.08 * z) + p.j * 0.35;
        const near = Math.exp(-((x - lx) ** 2) / (w * w * 0.02)), crest = Math.max(0, n) ** 2 * 0.9 + Math.abs(e) * 1.8;
        const b = (0.05 + crest * 0.5 + near * 0.28) * (0.4 + p.s * 0.6);
        put(x, y, b, [cool[0] + (lamp[0] - cool[0]) * near, cool[1] + (lamp[1] - cool[1]) * near, cool[2] + (lamp[2] - cool[2]) * near]);
      }
    },
  },
  // The connections board, in board units (o.k is its scale): two wide rings and
  // a glow around Mark, and specks going down each live wire in its service's colour.
  streams: {
    make(r) {
      return { ring: Array.from({ length: 15000 }, () => ({ a: r(), off: gauss(r) * 0.07 + (r() < 0.15 ? gauss(r) * 0.12 : 0), s: 0.3 + r() * 0.7 })),
        core: Array.from({ length: 13000 }, () => ({ a: r() * 6.2832, d: Math.abs(gauss(r)), s: r(), v: r() })),
        wire: Array.from({ length: 420 }, () => ({ f: r(), n: gauss(r), m: gauss(r), s: 0.4 + r() * 0.6, v: 0.7 + r() * 0.6 })) };
    },
    draw(put, w, h, t, parts, o) {
      if (!o.k) return;
      const px = w / (o.cw || w), X = (x) => (x * o.k + o.pad) * px, Y = (y) => (y * o.k + o.pad) * px, u = o.k * px;
      const lamp = rgb(o.color || "#e8b86a"), cx = X(o.cx), cy = Y(o.cy), quick = o.busy ? 3 : 1;
      const dab = (x, y, b, c) => { put(x, y, b, c); put(x + 1, y, b * 0.6, c); put(x, y + 1, b * 0.6, c); };
      [[440, -0.24, [0.62, 0.86, 0.78]], [470, 0.24, [0.95, 0.66, 0.5]]].forEach(([R, tilt, col], n) => {
        const ct = Math.cos(tilt), st = Math.sin(tilt);
        for (let i = n; i < parts.ring.length; i += 2) {
          const p = parts.ring[i], th = (p.a + t * 0.004 * quick * (n ? -1 : 1)) * 6.2832, rr = R * u * (1 + p.off), x = Math.cos(th) * rr, z = Math.sin(th), y = z * rr * 0.42;
          dab(cx + x * ct - y * st, cy + x * st + y * ct, p.s * (0.62 + 0.38 * z) * (0.62 + 0.38 * Math.cos(th * 2 + n)), col);
        }
      });
      for (const p of parts.core) {
        const d = (p.d + t * 0.02 * quick * (0.4 + p.v)) % 2.5, a = p.a + d * 0.2;
        dab(cx + Math.cos(a) * d * 190 * u, cy + Math.sin(a) * d * 135 * u, Math.exp(-d * d * 0.62) * p.s * (o.busy ? 1 : 0.68), lamp);
      }
      for (const l of o.links || []) {
        const col = rgb(l.color), live = l.state === "ok", seg = [];
        let len = 0;
        for (let i = 1; i < l.pts.length; i++) { const [x0, y0] = l.pts[i - 1], [x1, y1] = l.pts[i], d = Math.hypot(x1 - x0, y1 - y0); if (d) { seg.push([len, d, x0, y0, (x1 - x0) / d, (y1 - y0) / d]); len += d; } }
        for (let i = 0; i < (live ? 420 : 110); i++) {
          const p = parts.wire[i], at = ((live ? p.f + t * 0.035 * quick * p.v : p.f) % 1) * len, g = seg.find((q) => at <= q[0] + q[1]) || seg[seg.length - 1];
          const e = at - g[0], spread = live ? 9 : 5;
          dab(X(g[2] + g[4] * e + p.n * spread), Y(g[3] + g[5] * e + p.m * spread), p.s * (live ? 0.95 : 0.45) * Math.exp(-(p.n * p.n + p.m * p.m) * 0.25), col);
        }
      }
    },
  },
};

export function grain(canvas, kind, opts = {}, motion = () => true) {
  const scene = SCENES[kind], parts = scene.make(rnd(7919)), ctx = canvas.getContext("2d");
  let o = opts, w = 0, h = 0, buf, img, timer = 0, t0 = performance.now(), last = "", dpr = 1;
  function size() {
    dpr = Math.min(window.devicePixelRatio || 1, 1.5);
    const cw = Math.round(canvas.clientWidth * dpr), ch = Math.round(canvas.clientHeight * dpr);
    if (!cw || !ch) return false;
    if (cw !== w || ch !== h) { w = canvas.width = cw; h = canvas.height = ch; buf = new Float32Array(w * h * 3); img = ctx.createImageData(w, h); last = ""; }
    return true;
  }
  const put = (x, y, b, c) => {
    x |= 0; y |= 0;
    if (x < 0 || y < 0 || x >= w || y >= h || !(b > 0)) return;
    const i = (y * w + x) * 3;
    buf[i] += b * c[0]; buf[i + 1] += b * c[1]; buf[i + 2] += b * c[2];
  };
  function frame(t) {
    buf.fill(0);
    scene.draw(put, w, h, t, parts, { ...o, cw: canvas.clientWidth });
    const d = img.data;
    for (let i = 0, j = 0; i < buf.length; i += 3, j += 4) {
      const m = Math.max(buf[i], buf[i + 1], buf[i + 2]);
      if (!m) { d[j + 3] = 0; continue; }
      const a = Math.min(1, m); // the colour at full, the light as opacity
      d[j] = buf[i] / m * 255; d[j + 1] = buf[i + 1] / m * 255; d[j + 2] = buf[i + 2] / m * 255; d[j + 3] = a * 255;
    }
    ctx.putImageData(img, 0, 0);
  }
  function tick() {
    timer = setTimeout(tick, 70);
    if (document.hidden || !canvas.offsetParent || !size()) return;
    if (motion()) { last = ""; frame((performance.now() - t0) / 1000 + 40); return; }
    const key = JSON.stringify(o); // still: only when what it says changes
    if (key !== last) { last = key; frame(40); }
  }
  tick();
  return { set(next) { o = { ...o, ...next }; }, stop() { clearTimeout(timer); } };
}
