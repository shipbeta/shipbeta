// Draws the pictures that the dashboard shares with this site: npm run art
import { copyFileSync, writeFileSync } from "node:fs"
import { scene, travel, view } from "../src/data/depot.ts"
import { unboxed, unboxedView } from "../src/data/unboxed.ts"

const web = new URL("../../web/public/", import.meta.url)
const file = (v: typeof view, art: string, style = "") =>
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${v.x} ${v.y} ${v.w} ${v.h}" font-family="system-ui, sans-serif">${style}${art}</svg>\n`
writeFileSync(new URL("box.svg", web), file(unboxedView, unboxed("builds")))
writeFileSync(new URL("depot.svg", web), file(view, scene(), `<style>.go{transform:translate(calc(${travel.x}px*var(--p)),calc(${travel.y}px*var(--p)))}</style>`))
copyFileSync(new URL("../public/logo.svg", import.meta.url), new URL("logo.svg", web))
