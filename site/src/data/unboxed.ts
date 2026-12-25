import { at, box, icon, n, onLeft, onRight, onTop, parcelPaint, poly, line, shadow, type IconName, type Skin } from "./iso.ts"

const W = 200 // the box is square
const H = 92
const F = 62 // how far its flaps fold out
const edge = 'stroke="#6d451d" stroke-width="1.2" stroke-linejoin="round"'
const skin = (top: string, left: string, right: string, e: string): Skin => ({ top, left, right, edge: e })

function database(x: number, y: number, z: number, r: number, h: number) {
  const [cx, cy] = at(x, y, z)
  const [rx, ry] = [n(r * 1.2247), n(r * 0.7071)]
  const band = (dy: number) => `<path d="M${n(cx - rx)} ${n(cy - dy)}a${rx} ${ry} 0 0 0 ${2 * rx} 0" fill="none" stroke="#0a3f33" stroke-width="2.4"/>`
  return `<path d="M${n(cx - rx)} ${n(cy - h)}V${cy}a${rx} ${ry} 0 0 0 ${2 * rx} 0V${n(cy - h)}z" fill="url(#u-db)" stroke="#0a3f33" stroke-width="1.2"/>${band(h / 3)}${band((h * 2) / 3)}` +
    [1 / 6, 1 / 2, 5 / 6].map((k, i) => `<circle cx="${n(cx - rx * 0.52)}" cy="${n(cy - h * k + ry * 0.86)}" r="3" fill="${i === 1 ? "#ffd34d" : "#7dffb8"}"/>`).join("") +
    `<ellipse cx="${cx}" cy="${n(cy - h)}" rx="${rx}" ry="${ry}" fill="#a5e6cd" stroke="#0a3f33" stroke-width="1.2"/><ellipse cx="${cx}" cy="${n(cy - h)}" rx="${n(rx * 0.72)}" ry="${n(ry * 0.72)}" fill="none" stroke="#5fb997" stroke-width="2"/>`
}

function server(x: number, y: number, z: number) {
  const [w, d, h] = [96, 74, 27]
  let s = ""
  for (let i = 0; i < 3; i++) {
    const at = z + i * (h + 3)
    if (i) s += box(x + 6, y + 6, at - 3, w - 12, d - 12, 3, skin("#111816", "#111816", "#0b100f", "#0b100f"))
    s += box(x, y, at, w, d, h, skin("#ff8a55", "url(#u-server)", "#b8420f", "#5f210a"), 1.2)
    s += onLeft(x, y + d, at + h, `<rect x="6" y="6" width="${w - 12}" height="15" rx="2.5" fill="#2b1206"/><circle cx="14" cy="13.5" r="3" fill="#5dffa0"/><circle cx="23" cy="13.5" r="3" fill="${i === 1 ? "#ffd34d" : "#5dffa0"}"/>${
      i === 1 ? '<text x="58" y="18" text-anchor="middle" font-size="12.5" font-weight="800" fill="#ffe2bd">ShipBeta</text>' : '<path d="M34 10h48M34 13.5h48M34 17h48" stroke="#80401f" stroke-width="1.6"/>'}`)
    s += onRight(x + w, y + d, at + h, `<path d="M10 8v12M17 8v12M24 8v12M31 8v12M38 8v12M45 8v12M52 8v12M59 8v12" stroke="#6b240a" stroke-width="2.6" stroke-linecap="round"/>`)
  }
  return s + onTop(x, y, z + 3 * h + 6, `<path d="M10 10h${w - 20}v${d - 20}h-${w - 20}z" fill="none" stroke="#ffb48e" stroke-width="1.5"/>`)
}

/** Flat art with some thickness, facing the lower left. */
const thick = (x: number, y: number, z: number, depth: number, side: string, front: string) =>
  Array.from({ length: depth }, (_, i) => onLeft(x, y + i, z, side)).join("") + onLeft(x, y + depth, z, front)

const lock = (x: number, y: number, z: number) => {
  const shackle = (c: string, w: number) => `<path d="M15 34V21a17 17 0 0 1 34 0v13" fill="none" stroke="${c}" stroke-width="${w}"/>`
  return thick(x, y, z, 15, `${shackle("#6d7a76", 9)}<rect y="31" width="64" height="52" rx="9" fill="#8a5a00"/>`,
    `${shackle("#dfe6e3", 9)}${shackle("#fff", 2)}<rect y="31" width="64" height="52" rx="9" fill="url(#u-gold)" stroke="#7a4d00" stroke-width="1.2"/><path d="M19 57l9 10 18-21" fill="none" stroke="#3d2600" stroke-width="7" stroke-linecap="round" stroke-linejoin="round"/>`)
}
const key = (x: number, y: number, z: number) => {
  const shape = "M20 0a20 20 0 0 1 5 39.4V86h13v10H25v6h9v10H15V39.4A20 20 0 0 1 20 0zM20 11a9 9 0 1 0 0 18 9 9 0 0 0 0-18z"
  return thick(x, y, z, 9, `<path d="${shape}" fill="#87908d" fill-rule="evenodd"/>`, `<path d="${shape}" fill="url(#u-steel)" fill-rule="evenodd" stroke="#4b5552" stroke-width="1.2"/>`)
}

const big = (k: number, x: number, y: number, z: number, draw: typeof lock) => `<g transform="translate(${at(x, y, z).join(" ")}) scale(${k})">${draw(0, 0, 0)}</g>`

const app = (name: IconName, size: number, side: string) => (x: number, y: number, z: number) =>
  thick(x, y, z, 13, `<rect width="${size}" height="${size}" rx="${size * 0.23}" fill="${side}"/>`, icon(name, size))

/** What the setup brings. */
const kit = () => database(58, 58, 78, 47, 104) + big(1.35, 128, 12, 216, lock) + big(1.35, 8, 118, 232, key) + server(82, 100, 62)
/** Apps, for places where people upload one. */
const builds = () =>
  app("tideline", 84, "#0b4a85")(62, 6, 214) + app("fernwood", 78, "#155a34")(-4, 92, 196) + app("echo", 78, "#3d2193")(140, 52, 176) + app("lantern", 92, "#a83c08")(72, 116, 168)

/** An opened parcel and what's in it. */
export function unboxed(contents: "kit" | "builds" = "kit") {
  const paint = `<defs>${parcelPaint}
    <linearGradient id="u-db"><stop stop-color="#3f9d7d"/><stop offset=".35" stop-color="#63c4a2"/><stop offset="1" stop-color="#1f6b54"/></linearGradient>
    <linearGradient id="u-server" x2="0" y2="1"><stop stop-color="#ff7031"/><stop offset="1" stop-color="#e4530f"/></linearGradient>
    <linearGradient id="u-gold" x2=".5" y2="1"><stop stop-color="#ffe07a"/><stop offset="1" stop-color="#f2a91d"/></linearGradient>
    <linearGradient id="u-steel" x2="1" y2="1"><stop stop-color="#f6f9f8"/><stop offset="1" stop-color="#aeb9b5"/></linearGradient>
    <linearGradient id="u-deep" x2="0" y2="1"><stop stop-color="#a9763c"/><stop offset="1" stop-color="#5d3a17"/></linearGradient></defs>`
  const flap = (pts: [number, number, number][], fill: string) => poly(pts, fill, edge)
  let s = shadow(0, 0, W, W, 46, 0, 0.2)
  // The far flaps and the inside.
  s += flap([[0, 0, H], [W, 0, H], [W - 10, -F, H + 24], [10, -F, H + 24]], "url(#card-c-top)")
  s += flap([[0, 0, H], [0, W, H], [-F, W - 10, H + 24], [-F, 10, H + 24]], "url(#card-c-top)")
  s += poly([[0, 0, 0], [W, 0, 0], [W, W, 0], [0, W, 0]], "#4a2d10")
  s += poly([[0, 0, 0], [W, 0, 0], [W, 0, H], [0, 0, H]], "url(#u-deep)", edge) + poly([[0, 0, 0], [0, W, 0], [0, W, H], [0, 0, H]], "#8d5f2b", edge)
  s += contents === "kit" ? kit() : builds()
  // The near sides, their flaps folded down.
  s += poly([[0, W, 0], [W, W, 0], [W, W, H], [0, W, H]], "url(#card-a-left)", edge) + poly([[W, W, 0], [W, 0, 0], [W, 0, H], [W, W, H]], "url(#card-a-right)", edge)
  s += onLeft(0, W, H, `<g transform="translate(18 38)"><rect width="112" height="42" rx="2" fill="#fffdf8"/><text x="10" y="18" font-size="13" font-weight="850" fill="#1b1510">Handle with care</text><path d="${[0, 3, 5, 9, 11, 15, 18, 20, 25, 28, 30, 34, 38, 41, 43, 48, 52, 55, 57, 62].map((v) => `M${10 + v * 1.4} 24v12`).join("")}" stroke="#1b1510" stroke-width="1.7"/></g>`)
  s += onRight(W, W, H, `<path transform="translate(136 44) scale(2.5)" d="M4 12V3M1 6l3-4 3 4M12 12V3M9 6l3-4 3 4M0 15h16" fill="none" stroke="#4d2d0f" stroke-width="1.6" opacity=".8"/>`)
  s += poly([[8, W + 2, H - 2], [W - 4, W + 2, H - 2], [W - 12, W + F - 12, H - 40], [18, W + F - 12, H - 40]], "rgb(60 32 6 / .28)")
  s += flap([[0, W, H], [W, W, H], [W - 10, W + F, H - 16], [10, W + F, H - 16]], "url(#card-b-top)")
  s += flap([[W, W, H], [W, 0, H], [W + F, 10, H - 16], [W + F, W - 10, H - 16]], "url(#card-b-top)")
  s += poly([[W * 0.42, W, H], [W * 0.58, W, H], [W * 0.58, W + F, H - 16], [W * 0.42, W + F, H - 16]], "rgb(255 238 196 / .55)")
  return paint + s + line([[1, W, H], [W, W, H], [W, 1, H]], "#ffe9c4", 1.6)
}
const [l] = at(-F, W)
const [r] = at(W + F, 0)
export const unboxedView = { x: l - 8, y: -196, w: r - l + 16, h: at(W, W)[1] + 196 + 46 }
