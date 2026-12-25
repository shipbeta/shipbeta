// A small isometric drawing kit. x runs down to the right, y down to the left, z up.
const C = Math.cos(Math.PI / 6)
export const n = (v: number) => Math.round(v * 10) / 10
export const at = (x: number, y: number, z = 0): [number, number] => [n((x - y) * C), n((x + y) / 2 - z)]
type P3 = [number, number, number]
export const poly = (pts: P3[], fill: string, more = "") =>
  `<polygon points="${pts.map((p) => at(...p).join(",")).join(" ")}" fill="${fill}" ${more}/>`
export const line = (pts: P3[], stroke: string, width = 1, more = "") =>
  `<polyline points="${pts.map((p) => at(...p).join(",")).join(" ")}" fill="none" stroke="${stroke}" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round" ${more}/>`

/** Draws flat art on a side of something: u to the right, v down. */
export const onLeft = (x: number, y: number, z: number, art: string) => `<g transform="matrix(${n4(C)} .5 0 1 ${at(x, y, z).join(" ")})">${art}</g>`
export const onRight = (x: number, y: number, z: number, art: string) => `<g transform="matrix(${n4(C)} -.5 0 1 ${at(x, y, z).join(" ")})">${art}</g>`
export const onTop = (x: number, y: number, z: number, art: string) => `<g transform="matrix(${n4(C)} .5 -${n4(C)} .5 ${at(x, y, z).join(" ")})">${art}</g>`
function n4(v: number) { return Math.round(v * 1e4) / 1e4 }

export type Skin = { top: string; left: string; right: string; edge: string }
export function box(x: number, y: number, z: number, w: number, d: number, h: number, s: Skin, stroke = 1) {
  const line = `stroke="${s.edge}" stroke-width="${stroke}" stroke-linejoin="round"`
  return (
    poly([[x, y + d, z], [x + w, y + d, z], [x + w, y + d, z + h], [x, y + d, z + h]], s.left, line) +
    poly([[x + w, y + d, z], [x + w, y, z], [x + w, y, z + h], [x + w, y + d, z + h]], s.right, line) +
    poly([[x, y, z + h], [x + w, y, z + h], [x + w, y + d, z + h], [x, y + d, z + h]], s.top, line)
  )
}
/** The shadow something throws on the ground, away from the light at the upper left. */
export const shadow = (x: number, y: number, w: number, d: number, s: number, z = 0, o = 0.24) =>
  poly([[x + w, y, z], [x + w + s, y + s * 0.3, z], [x + w + s, y + d + s * 0.3, z], [x + s, y + d + s * 0.3, z], [x, y + d, z]], `rgb(20 14 6 / ${o})`)

export const icons = {
  lantern: ["#ffb23e", "#f0601a", `<path d="M19 13a5 5 0 0 1 10 0" fill="none" stroke="#5b1d05" stroke-width="2.4"/><path d="M16 14h16l2 4H14zM15 34h18v4H15z" fill="#5b1d05"/><path d="M17 18h14l1.5 16h-17z" fill="#fff3c9"/><path d="M24 21c4 4 4 6 4 8a4 4 0 0 1-8 0c0-2 0-4 4-8z" fill="#ff7a1f"/>`],
  tideline: ["#5fd0e8", "#1268b8", `<circle cx="33" cy="15" r="5" fill="#fff6c9"/><path d="M0 25c6-6 10-6 16 0s10 6 16 0 10-6 16 0v23H0z" fill="#fff" opacity=".45"/><path d="M0 32c6-6 10-6 16 0s10 6 16 0 10-6 16 0v16H0z" fill="#fff"/>`],
  fernwood: ["#a8dc72", "#24824d", `<path d="M36 10C18 11 11 19 12 34c14 1 23-6 24-24z" fill="#fff"/><path d="M10 40C15 30 21 24 29 18M17 31v-8M20 27h8" fill="none" stroke="#24824d" stroke-width="2.4" stroke-linecap="round"/>`],
  echo: ["#b79bff", "#5b35c9", `<path d="M12 11h24a4 4 0 0 1 4 4v14a4 4 0 0 1-4 4H23l-8 7v-7h-3a4 4 0 0 1-4-4V15a4 4 0 0 1 4-4z" fill="#fff"/><path d="M16 20v4M21 17v10M26 19v6M31 16v12" stroke="#5b35c9" stroke-width="2.8" stroke-linecap="round"/>`],
  summit: ["#ff9d8a", "#c92f56", `<circle cx="34" cy="14" r="4.5" fill="#ffe2a8"/><path d="M4 39l13-22 8 12 5-7 14 17z" fill="#fff"/><path d="M17 17l5.5 8-4-1-2.5 3-3-3z" fill="#f3a5b0"/>`],
} satisfies Record<string, [string, string, string]>
export type IconName = keyof typeof icons

/** An app icon, 48 by 48. */
export const icon = (name: IconName, size = 48, x = 0, y = 0) =>
  `<svg x="${x}" y="${y}" width="${size}" height="${size}" viewBox="0 0 48 48"><defs><linearGradient id="i-${name}" x2="0.3" y2="1"><stop stop-color="${icons[name][0]}"/><stop offset="1" stop-color="${icons[name][1]}"/></linearGradient><clipPath id="c-${name}"><rect width="48" height="48" rx="11"/></clipPath></defs><g clip-path="url(#c-${name})"><rect width="48" height="48" fill="url(#i-${name})"/>${icons[name][2]}<path d="M0 0h48v13C32 20 16 20 0 13z" fill="#fff" opacity=".1"/></g><rect x=".6" y=".6" width="46.8" height="46.8" rx="10.5" fill="none" stroke="#fff" stroke-opacity=".35" stroke-width="1.2"/></svg>`

/** A cardboard parcel with tape, a label and print marks. */
export function parcel(x: number, y: number, z: number, w: number, d: number, h: number, app?: IconName, tone = 0) {
  const card = (["a", "b", "c"] as const)[tone % 3]
  const skin = { top: `url(#card-${card}-top)`, left: `url(#card-${card}-left)`, right: `url(#card-${card}-right)`, edge: "#6d451d" }
  const t = d * 0.2
  const mid = y + d / 2
  const tape = "rgb(255 238 196 / 0.62)"
  let s = box(x, y, z, w, d, h, skin, 0.9)
  // The two flaps meet under the tape; the tape folds over the edge.
  s += line([[x, mid, z + h], [x + w, mid, z + h]], "#7a5022", 1)
  s += poly([[x, mid - t / 2, z + h], [x + w, mid - t / 2, z + h], [x + w, mid + t / 2, z + h], [x, mid + t / 2, z + h]], tape)
  s += poly([[x + w, mid + t / 2, z + h], [x + w, mid - t / 2, z + h], [x + w, mid - t / 2, z + h * 0.66], [x + w, mid + t / 2, z + h * 0.66]], "rgb(255 232 184 / 0.45)")
  s += line([[x + 1, mid - t / 2 + 1, z + h], [x + w - 1, mid - t / 2 + 1, z + h]], "rgb(255 255 255 / 0.6)", 0.8)
  // Light catches the edges nearest to us.
  s += line([[x + 1, y + d, z + h - 0.7], [x + w, y + d, z + h - 0.7], [x + w, y + 1, z + h - 0.7]], "rgb(255 236 200 / 0.65)", 1)
  s += line([[x + w, y + d, z + 1], [x + w, y + d, z + h - 1]], "rgb(255 236 200 / 0.4)", 0.9)
  // This way up.
  const m = Math.min(d, h) * 0.24
  s += onRight(x + w, y + d, z + h, `<path transform="translate(${n(d * 0.12)} ${n(h * 0.56)}) scale(${n(m) / 10})" d="M4 12V3M1 6l3-4 3 4M12 12V3M9 6l3-4 3 4M0 15h16" fill="none" stroke="#5a3715" stroke-width="1.7" opacity=".75"/>`)
  if (app) {
    const lh = h * 0.74
    const lw = Math.min(w * 0.84, lh * 1.5)
    const i = lh * 0.66
    s += onLeft(x + (w - lw) / 2, y + d, z + h - (h - lh) / 2, `<rect x=".8" y="1.2" width="${n(lw)}" height="${n(lh)}" rx="1.5" fill="#4a2c0d" opacity=".35"/><rect width="${n(lw)}" height="${n(lh)}" rx="1.5" fill="#fffdf8"/>${icon(app, n(i), n(lh * 0.1), n(lh * 0.1))}<path d="${[0, 1.6, 2.6, 4.6, 5.6, 7.8].map((b, k) => `M${n(lh * 0.86 + b * (lw - lh * 0.95) / 9)} ${n(lh * 0.12)}v${n(lh * 0.6)}`).join("")}" stroke="#1b1510" stroke-width="${n(lh * 0.035)}"/><path d="M${n(lh * 0.1)} ${n(lh * 0.87)}h${n(lw * 0.7)}" stroke="#a9a095" stroke-width="${n(lh * 0.06)}"/>`)
  }
  return s
}
export const parcelPaint = (
  [["a", "#eec48b", "#e0ad6c", "#d29a56", "#bf8443", "#ab7335", "#955f27"], ["b", "#e6b778", "#d69e59", "#c68b46", "#b07536", "#9c6529", "#86531e"], ["c", "#f4d3a2", "#e6bb80", "#dba968", "#c89150", "#b67e40", "#a06b31"]] as const
).map(([k, t1, t2, l1, l2, r1, r2]) =>
  `<linearGradient id="card-${k}-top" x2="1" y2="1"><stop stop-color="${t1}"/><stop offset="1" stop-color="${t2}"/></linearGradient><linearGradient id="card-${k}-left" x2="0.2" y2="1"><stop stop-color="${l1}"/><stop offset="1" stop-color="${l2}"/></linearGradient><linearGradient id="card-${k}-right" x2="0" y2="1"><stop stop-color="${r1}"/><stop offset="1" stop-color="${r2}"/></linearGradient>`).join("")
