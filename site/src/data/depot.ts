import { at, box, icon, line, n, onLeft, onRight, onTop, parcel, parcelPaint, poly, shadow, type IconName, type Skin } from "./iso.ts"

const skin = (top: string, left: string, right: string, edge: string): Skin => ({ top, left, right, edge })
const steel = skin("#5d6b68", "#46534f", "#333e3b", "#1b2422")
const W = 780
const D = 500

function tree(x: number, y: number, s = 1) {
  const [px, py] = at(x, y)
  const r = (dx: number, dy: number, q: number, f: string) => `<circle cx="${n(px + dx * s)}" cy="${n(py - dy * s)}" r="${n(q * s)}" fill="${f}"/>`
  return `<ellipse cx="${n(px + 9 * s)}" cy="${n(py + 3 * s)}" rx="${n(23 * s)}" ry="${n(9 * s)}" fill="rgb(20 14 6 / .25)"/><path d="M${n(px - 3 * s)} ${py}v${n(-26 * s)}h${n(6 * s)}V${py}z" fill="#6a4526"/>` +
    r(0, 36, 20, "#1d5a3a") + r(-10, 32, 14, "#2a7349") + r(9, 34, 14, "#236541") + r(-4, 47, 15, "#348655") + r(-8, 51, 8, "#55a56c") + r(5, 42, 6, "#3f9560")
}
function lamp(x: number, y: number) {
  const [px, py] = at(x, y)
  return `<ellipse cx="${px}" cy="${py}" rx="34" ry="17" fill="url(#pool)"/><path d="M${px} ${py}v-66" stroke="#27332f" stroke-width="3" stroke-linecap="round"/><circle cx="${px}" cy="${py - 68}" r="17" fill="url(#pool)"/><path d="M${px - 6} ${py - 66}l2-10h8l2 10z" fill="#ffe9a3" stroke="#27332f" stroke-width="1.5"/><path d="M${px - 7} ${py - 76}h14l-4-5h-6z" fill="#27332f"/>`
}
function person(x: number, y: number, vest: string, skinTone: string, hat: string) {
  const [px, py] = at(x, y)
  return `<ellipse cx="${px + 3}" cy="${py + 1}" rx="9" ry="4" fill="rgb(20 14 6 / .3)"/><g transform="translate(${px} ${py})"><path d="M-3.5 0v-13M3 1v-14" stroke="#26344a" stroke-width="4.6" stroke-linecap="round"/><path d="M-6-13c-1-9 0-15 6-15s7 6 6 15z" fill="${vest}"/><path d="M-6-18H6" stroke="#fff6cf" stroke-width="2"/><path d="M-6-25l-3 10M6-25l3 10" stroke="${vest}" stroke-width="3.4" stroke-linecap="round"/><circle cy="-32" r="5" fill="${skinTone}"/><path d="M-5.5-33a5.5 5.5 0 0 1 11 0z" fill="${hat}"/></g>`
}

function depot() {
  const [x, y, w, d, h] = [40, 95, 195, 250, 150]
  const wall = skin("#e9dfcc", "url(#wall-left)", "url(#wall-right)", "#5b4a35")
  let s = shadow(x, y, w, d, 46) + box(x, y, 0, w, d, h, wall, 1.2)
  // Ribbed metal walls on a brick base.
  s += onLeft(x, y + d, h, Array.from({ length: 27 }, (_, i) => `<path d="M${7 * (i + 1)} 0v${h - 24}" stroke="#a8967a" stroke-opacity=".38"/>`).join("") + `<rect y="${h - 24}" width="${w}" height="24" fill="#a4512f"/>` + bricks(w, h - 24, 24))
  s += onRight(x + w, y + d, h, Array.from({ length: 34 }, (_, i) => `<path d="M${7 * (i + 1)} 0v${h - 24}" stroke="#6f5e45" stroke-opacity=".34"/>`).join("") + `<rect y="${h - 24}" width="${d}" height="24" fill="#7d3a20"/>` + bricks(d, h - 24, 24))
  // Loading doors, one of them open and lit.
  const door = (u: number, open: boolean) => `<rect x="${u - 3}" y="69" width="58" height="81" fill="#3a2f22"/><rect x="${u}" y="72" width="52" height="78" fill="${open ? "url(#inside)" : "#c9d2cc"}"/>${Array.from({ length: open ? 3 : 11 }, (_, i) => `<path d="M${u} ${79 + i * 6.6}h52" stroke="#87938c" stroke-width="1.2"/>`).join("")}${open ? `<rect x="${u}" y="72" width="52" height="22" fill="#c9d2cc"/><path d="M${u} 79h52M${u} 86h52" stroke="#87938c" stroke-width="1.2"/><path d="M${u + 6} 150v-19h17v19zM${u + 24} 150v-26h20v26zM${u + 9} 131v-14h13v14z" fill="#c48c4b" stroke="#6d451d"/>` : ""}`
  s += onLeft(x, y + d, h, door(18, false) + door(92, true) + `<g transform="translate(17 18)"><rect width="134" height="36" rx="4" fill="#0f3b32" stroke="#08231d"/><text x="67" y="26" text-anchor="middle" font-size="24" font-weight="850" fill="#fff" style="font-stretch:84%">ShipBeta</text></g>`)
  // Lit windows and the way out for the belt.
  const win = (u: number, v: number, lit = true) => `<rect x="${u}" y="${v}" width="24" height="30" fill="${lit ? "url(#lit)" : "#3c4b52"}" stroke="#3a2f22" stroke-width="2.4"/><path d="M${u + 12} ${v}v30M${u} ${v + 14}h24" stroke="#3a2f22" stroke-width="1.5"/>`
  s += onRight(x + w, y + d, h, win(18, 22) + win(56, 22, false) + win(94, 22) + win(170, 22) + win(208, 22) + win(170, 74) + win(208, 74, false) + win(14, 74) +
    `<rect x="54" y="34" width="0" height="0"/><rect x="52" y="61" width="84" height="89" fill="#2b2118"/><rect x="58" y="67" width="72" height="83" fill="url(#hole)"/><path d="M58 67h72v7H58z" fill="#ffb52e"/><path d="M58 74l7-7h8l-7 7zM74 74l7-7h8l-7 7zM90 74l7-7h8l-7 7zM106 74l7-7h8l-7 7zM122 74l7-7h1v6l-1 1z" fill="#2b2118"/>`)
  // Roof with a raised edge, skylights and vents.
  s += box(x - 5, y - 5, h, w + 10, d + 10, 11, skin("#ff7a45", "#e2541f", "#b63d12", "#6b240a"), 1.2)
  s += poly([[x + 4, y + 4, h + 11], [x + w - 4, y + 4, h + 11], [x + w - 4, y + d - 4, h + 11], [x + 4, y + d - 4, h + 11]], "#d64c1b", 'stroke="#9d3410"')
  for (const [a, b] of [[28, 160], [100, 160]] as const) s += onTop(x + a, y + b, h + 11, `<rect width="52" height="62" fill="#ffe08a" stroke="#6b240a" stroke-width="2.4"/><path d="M26 0v62M0 31h52" stroke="#6b240a" stroke-width="1.8"/><path d="M4 27L24 4M30 58L48 36" stroke="#fff" stroke-width="3" opacity=".7"/>`)
  s += shadow(x + 26, y + 34, 50, 40, 14, h + 11) + box(x + 26, y + 34, h + 11, 50, 40, 24, skin("#cfd6d2", "#a9b3ae", "#808b86", "#3b4643"))
  s += onTop(x + 26, y + 34, h + 35, `<circle cx="25" cy="20" r="14" fill="#4e5a56"/><g class="fan"><path d="M25 7v26M12 20h26" stroke="#a9b3ae" stroke-width="4"/></g><circle cx="25" cy="20" r="3" fill="#dfe5e2"/>`)
  s += shadow(x + 120, y + 40, 26, 26, 12, h + 11) + box(x + 120, y + 40, h + 11, 26, 26, 34, skin("#cfd6d2", "#a9b3ae", "#808b86", "#3b4643"))
  return s
}
function bricks(w: number, y: number, h: number) {
  let p = ""
  for (let r = 0; r < h / 6; r++) {
    p += `M0 ${y + r * 6}h${w}`
    for (let u = (r % 2) * 7 + 7; u < w; u += 14) p += `M${u} ${y + r * 6}v6`
  }
  return `<path d="${p}" stroke="#3f1a0b" stroke-opacity=".35" stroke-width=".8" fill="none"/>`
}

const X0 = 235 // the depot's wall
const X1 = 622 // the back of the phone
const Y = 250 // the middle of the belt
function belt() {
  let s = shadow(X0, Y - 30, X1 - X0, 60, 12)
  for (let x = X0 + 14; x < X1; x += 62) s += box(x, Y + 20, 0, 6, 6, 20, steel)
  s += box(X0, Y - 30, 16, X1 - X0, 60, 9, skin("#3d4946", "url(#rail)", "#2a3431", "#141b19"), 1.1)
  s += onLeft(X0, Y + 30, 25, Array.from({ length: 25 }, (_, i) => `<circle cx="${8 + i * 15.5}" cy="4.6" r="2.5" fill="#e8eeeb" stroke="#1b2422"/>`).join(""))
  s += onTop(X0, Y - 25, 25.5, `<rect width="${X1 - X0}" height="50" fill="#26302d"/><g class="slats"><path d="${Array.from({ length: 42 }, (_, i) => `M${-20 + i * 10} 0v50`).join("")}" stroke="#3b4845" stroke-width="1.6"/></g><path d="M0 1h${X1 - X0}M0 49h${X1 - X0}" stroke="#ffb52e" stroke-width="2"/>`)
  return s
}
const gate = { x: 372, w: 26 }
const gateSkin = skin("#ff8a55", "#f0611f", "#bd430f", "#5f210a")
const gateBack = () => shadow(gate.x, Y - 46, gate.w, 14, 26) + box(gate.x, Y - 46, 0, gate.w, 14, 90, gateSkin)
const gateFront = () =>
  poly([[gate.x + 13, Y - 32, 26], [gate.x + 13, Y + 32, 26], [gate.x + 13, Y + 32, 90], [gate.x + 13, Y - 32, 90]], "url(#beam)", 'class="beam"') +
  shadow(gate.x, Y + 32, gate.w, 14, 22) + box(gate.x, Y + 32, 0, gate.w, 14, 90, gateSkin) +
  box(gate.x - 3, Y - 49, 90, gate.w + 6, 98, 20, gateSkin) +
  onRight(gate.x + gate.w + 3, Y + 49, 110, `<rect x="8" y="4" width="82" height="12" rx="3" fill="#2b1206"/><text x="49" y="13.5" text-anchor="middle" font-size="10" font-weight="800" fill="#ffd9a0">CHECKED</text>`) +
  onLeft(gate.x, Y + 46, 90, `<circle cx="13" cy="14" r="5" fill="#0c3d27"/><circle class="lamp" cx="13" cy="14" r="4" fill="#5dffa0"/><path d="M5 30h16M5 36h16M5 42h10" stroke="#5f210a" stroke-width="2"/>`)

export const apps: { icon: IconName; name: string; version: string; size: [number, number, number]; tone: number }[] = [
  { icon: "lantern", name: "Lantern", version: "2.4.0", size: [56, 42, 44], tone: 0 },
  { icon: "tideline", name: "Tideline", version: "3.1.0", size: [52, 40, 34], tone: 2 },
  { icon: "fernwood", name: "Fernwood", version: "1.8.2", size: [50, 42, 50], tone: 1 },
  { icon: "echo", name: "Echo Notes", version: "0.9.1", size: [56, 40, 36], tone: 0 },
  { icon: "summit", name: "Summit", version: "5.0.0", size: [50, 42, 45], tone: 2 },
]
const START = 150
const RUN = 434
const [stepX, stepY] = at(RUN, 0)
export const travel = { x: stepX, y: stepY }

function moving() {
  const clip = ([[X0, Y + 36, 82], [X0, Y - 35, 82], [760, Y - 35, 82], [760, Y - 35, 18], [760, Y + 36, 18], [X0, Y + 36, 18]] as const).map(([x, y, z]) => at(x!, y!, z!).join(",")).join(" ")
  // The furthest along is nearest to us, so it is drawn last.
  return `<clipPath id="out"><polygon points="${clip}"/></clipPath><g clip-path="url(#out)">${apps.map((a, i) => {
    const [w, d, h] = a.size
    return `<g class="go" style="--p:${i / apps.length}">${shadow(START, Y - d / 2, w, d, 8, 26, 0.4)}${parcel(START, Y - d / 2, 26, w, d, h, a.icon, a.tone)}</g>`
  }).join("")}</g>`
}

function phone() {
  const [x, y, w, h, t] = [X1, Y - 92, 184, 326, 18]
  const z = 12
  let s = shadow(x - 14, y - 12, 54, w + 24, 34) + box(x - 14, y - 12, 0, 50, w + 24, z, skin("#d7ddd9", "#aab4af", "#838e89", "#36413e"))
  s += Array.from({ length: t }, (_, i) => onRight(x + i, y + w, z + h, `<rect width="${w}" height="${h}" rx="30" fill="${i === 0 ? "#0d1210" : i > t - 3 ? "#8c9893" : "#4b5753"}"/>`)).join("")
  s += onRight(x + t, y + w, z + h, `<rect width="${w}" height="${h}" rx="30" fill="#101614" stroke="#a7b3ae" stroke-width="1.5"/><rect x="8" y="8" width="${w - 16}" height="${h - 16}" rx="23" fill="url(#screen)"/><rect x="${w / 2 - 25}" y="15" width="50" height="13" rx="6.5" fill="#101614"/>
    <text x="22" y="56" font-size="19" font-weight="850" fill="#1b1510">Your apps</text>
    ${apps.map((a, i) => `<g class="got" style="--p:${i / apps.length};transform-origin:92px ${88 + i * 47}px"><rect x="16" y="${68 + i * 47}" width="152" height="41" rx="11" fill="#fff" stroke="#e8dccb"/>${icon(a.icon, 30, 22, 73.5 + i * 47)}<text x="60" y="${86 + i * 47}" font-size="12.5" font-weight="800" fill="#1b1510"${i === 0 ? ' id="depot-name"' : ""}>${a.name}</text><text x="60" y="${100 + i * 47}" font-size="10" fill="#6b5d50">Version ${a.version}</text><circle cx="154" cy="${88.5 + i * 47}" r="7.5" fill="#0b7a4b"/><path d="M150.5 ${88.5 + i * 47}l2.6 2.8 4.5-5.4" stroke="#fff" stroke-width="1.9" fill="none" stroke-linecap="round"/></g>`).join("")}
    <path d="M8 31A23 23 0 0 1 31 8h70L8 196z" fill="#fff" opacity=".16"/>`)
  return s
}

function van() {
  const [x, y] = [330, 392]
  const wheel = (u: number) => `<circle cx="${u}" cy="0" r="11" fill="#1b1f1e"/><circle cx="${u}" cy="0" r="5" fill="#b9c3be"/>`
  let s = shadow(x, y, 158, 52, 24)
  s += box(x, y, 9, 108, 52, 62, skin("#fffaf0", "url(#van)", "#c9bda8", "#5b4a35"), 1.1)
  s += box(x + 108, y + 2, 9, 34, 48, 44, skin("#ff8a55", "#f0611f", "#bd430f", "#5f210a"), 1.1) + box(x + 142, y + 4, 9, 14, 44, 22, skin("#ff8a55", "#f0611f", "#bd430f", "#5f210a"), 1.1)
  s += onLeft(x, y + 52, 71, `<path d="M0 44h108v9H0z" fill="#f0611f"/><text x="54" y="31" text-anchor="middle" font-size="20" font-weight="850" fill="#0f3b32" style="font-stretch:84%">ShipBeta</text>`)
  s += onLeft(x + 108, y + 50, 53, `<path d="M5 6h24v16H5z" fill="#bfe3ea" stroke="#5f210a"/><path d="M8 20L20 7" stroke="#fff" stroke-width="3" opacity=".7"/>`)
  s += onRight(x + 142, y + 50, 53, `<path d="M4 4h40v16H4z" fill="#a9d5de" stroke="#5f210a"/><path d="M9 18L21 5" stroke="#fff" stroke-width="3" opacity=".6"/>`)
  s += onRight(x + 156, y + 48, 31, `<rect x="4" y="6" width="8" height="6" rx="2" fill="#fff3b0"/><rect x="32" y="6" width="8" height="6" rx="2" fill="#fff3b0"/><path d="M0 17h44" stroke="#5b2b14" stroke-width="4"/>`)
  return s + onLeft(x, y + 53, 11, wheel(24) + wheel(130))
}

function ground() {
  let s = poly([[0, D, 0], [W, D, 0], [W, D, -26], [0, D, -26]], "#7d5a35") + poly([[W, D, 0], [W, 0, 0], [W, 0, -26], [W, D, -26]], "#5f4225")
  s += poly([[0, D, -26], [W, D, -26], [W, D, -44], [0, D, -44]], "#4c4a45") + poly([[W, D, -26], [W, 0, -26], [W, 0, -44], [W, D, -44]], "#383631")
  s += onLeft(0, D, -26, Array.from({ length: 13 }, (_, i) => `<ellipse cx="${30 + i * 60}" cy="${6 + (i % 3) * 3}" rx="${11 + (i % 4) * 3}" ry="4" fill="#6b6962"/>`).join(""))
  s += onRight(W, D, -26, Array.from({ length: 8 }, (_, i) => `<ellipse cx="${28 + i * 60}" cy="${7 + (i % 3) * 3}" rx="${11 + (i % 4) * 3}" ry="4" fill="#53514b"/>`).join(""))
  s += onTop(0, 0, 0, `<rect width="${W}" height="${D}" fill="url(#grass)"/><path d="${Array.from({ length: 90 }, (_, i) => `M${(i * 137) % W} ${(i * 89) % D}l2-5 2 5`).join("")}" stroke="#2c7a49" stroke-width="1.2" fill="none"/>
    <rect x="24" y="78" width="730" height="290" rx="10" fill="#d9cfbd" stroke="#a89a83" stroke-width="2"/><path d="${Array.from({ length: 14 }, (_, i) => `M${76 + i * 50} 80v286`).join("")}${Array.from({ length: 5 }, (_, i) => `M26 ${126 + i * 48}h726`).join("")}" stroke="#bfb29b"/>
    <path d="M0 384h${W}v80H0z" fill="#4a4f4e"/><path d="M0 384h${W}M0 464h${W}" stroke="#d8d2c4" stroke-width="3"/><path d="M12 424h${W - 24}" stroke="#ffd34d" stroke-width="4" stroke-dasharray="30 24"/>`)
  return s + line([[0, D, 0], [W, D, 0], [W, 0, 0]], "#8ecb83", 2)
}

const pile = (x: number, y: number, list: [number, number, number, number, number, number, IconName?, number?][]) =>
  shadow(x, y, 92, 62, 22) + list.map(([a, b, z, w, d, h, i, t]) => parcel(x + a, y + b, z, w, d, h, i, t)).join("")

/** The whole scene, back to front. */
export function scene() {
  const paint = `<defs>${parcelPaint}
    <linearGradient id="grass" x2="1" y2="1"><stop stop-color="#5faf6b"/><stop offset="1" stop-color="#3f8f58"/></linearGradient>
    <linearGradient id="wall-left" x2="0" y2="1"><stop stop-color="#efe5d2"/><stop offset="1" stop-color="#d6c7ac"/></linearGradient>
    <linearGradient id="wall-right" x2="0" y2="1"><stop stop-color="#bcab8d"/><stop offset="1" stop-color="#a08e70"/></linearGradient>
    <linearGradient id="lit" x2="0" y2="1"><stop stop-color="#ffe89a"/><stop offset="1" stop-color="#ffb93c"/></linearGradient>
    <linearGradient id="inside" x2="0" y2="1"><stop stop-color="#7a4d1c"/><stop offset="1" stop-color="#ffc861"/></linearGradient>
    <linearGradient id="hole" x2="0" y2="1"><stop stop-color="#17110b"/><stop offset="1" stop-color="#4b3218"/></linearGradient>
    <linearGradient id="rail" x2="0" y2="1"><stop stop-color="#6f7f7a"/><stop offset="1" stop-color="#46534f"/></linearGradient>
    <linearGradient id="van" x2="0" y2="1"><stop stop-color="#fffdf6"/><stop offset="1" stop-color="#e6dbc6"/></linearGradient>
    <linearGradient id="screen" x2="0.4" y2="1"><stop stop-color="#fff4e2"/><stop offset="1" stop-color="#ffd9ae"/></linearGradient>
    <linearGradient id="beam" x2="0" y2="1"><stop stop-color="#5dffa0" stop-opacity=".12"/><stop offset="1" stop-color="#5dffa0" stop-opacity=".6"/></linearGradient>
    <radialGradient id="pool"><stop stop-color="#ffe9a3" stop-opacity=".55"/><stop offset="1" stop-color="#ffe9a3" stop-opacity="0"/></radialGradient></defs>`
  return paint + ground() + tree(30, 40, 1.1) + tree(130, 36) + tree(300, 38, 1.15) + tree(420, 42, 0.9) + tree(540, 36, 1.1) + tree(690, 44) + tree(745, 120, 0.9) +
    lamp(262, 96) + depot() +
    pile(330, 108, [[0, 0, 0, 48, 56, 42, , 1], [50, 6, 0, 42, 46, 34, , 0], [6, 8, 42, 40, 42, 30, "tideline", 2]]) +
    pile(470, 112, [[0, 0, 0, 56, 60, 48, , 0], [58, 8, 0, 34, 44, 28, , 2]]) + person(306, 176, "#ffb52e", "#8d5a3a", "#fff") +
    belt() + gateBack() + moving() + gateFront() + person(300, 306, "#ff7a2f", "#e0ac85", "#ffd34d") + phone() +
    pile(438, 312, [[0, 0, 0, 40, 40, 32, , 2], [42, 4, 0, 44, 42, 40, "summit", 0]]) + lamp(590, 362) + van() +
    tree(40, 482, 0.8) + tree(210, 484, 0.75) + tree(560, 484, 0.8) + tree(720, 484, 0.95)
}
const left = at(0, D)[0]
const right = at(W, 0)[0]
export const view = { x: left - 14, y: -170, w: right - left + 28, h: at(W, D)[1] + 44 + 170 + 14 }
