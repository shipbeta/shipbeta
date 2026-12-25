import { execFileSync } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { copyFileSync, readFileSync, writeFileSync } from "node:fs"
import path from "node:path"
import AxeBuilder from "@axe-core/playwright"
import { devices, expect, test, type Page } from "@playwright/test"

const apk = (name: string) => path.join(import.meta.dirname, "../../testdata/apk", name)

/** Checks a screen for accessibility problems, and saves a picture of it when SHOTS is set. */
async function shot(page: Page, name: string) {
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${name}.png`, animations: "disabled" })
  await page.waitForTimeout(200) // a dialog that is still fading in has low contrast
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`), name).toEqual([])
}

// The steps build on each other, the way a new user would go through them.
test.describe.configure({ mode: "serial" })

let page: Page
let link = ""
const problems: string[] = []

test.beforeAll(async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1200, height: 800 }, permissions: ["clipboard-read", "clipboard-write"] })
  page = await context.newPage()
  page.on("pageerror", (e) => problems.push(e.message))
  page.on("console", (m) => {
    // Failed requests are logged by the browser; the tests check those on purpose.
    if (m.type() === "error" && !m.text().startsWith("Failed to load resource")) problems.push(m.text())
  })
})

test.afterAll(() => {
  expect(problems, "errors in the browser console").toEqual([])
})

test("the first visit sets up the owner account", async () => {
  await page.goto("/")
  await expect(page.getByRole("heading", { name: "Set up ShipBeta" })).toBeVisible()
  await shot(page, "setup")
  await page.getByLabel("Setup code").fill("wrong")
  await page.getByLabel("Team or company name").fill("Acme Mobile")
  await page.getByLabel("Your name").fill("Ada")
  await page.getByLabel("Email").fill("ada@example.com")
  await page.getByLabel("Password", { exact: true }).fill("a long password")
  await page.getByRole("button", { name: "Create account" }).click()
  await expect(page.getByRole("alert")).toContainText("setup code isn't right")
  await page.getByLabel("Setup code").fill("e2e-setup-code-0123456789")
  await page.getByRole("button", { name: "Create account" }).click()
  await expect(page.getByRole("heading", { name: "Drop an IPA or APK anywhere" })).toBeVisible()
  await shot(page, "empty")
})

test("uploading a build leads straight to sharing it", async () => {
  await page.getByLabel("Choose IPA or APK files").setInputFiles([apk("classic-1.apk")])
  await expect(page.getByText("Ready to share")).toBeVisible()
  await expect(page.getByRole("link", { name: "Sample App" })).toBeVisible()
  await shot(page, "uploaded")
  await page.getByLabel("Uploads").getByRole("link", { name: "Share" }).click()
  await expect(page.getByRole("dialog", { name: "Share Sample App" })).toBeVisible()
  await expect(page.getByRole("radio", { name: /newest version/ })).toBeChecked()
  await page.getByRole("switch", { name: "Ask for a password" }).click()
  await page.getByLabel("Password", { exact: true }).fill("open sesame")
  await page.getByRole("switch", { name: "Stop working after a date" }).click()
  await page.getByRole("switch", { name: "Limit the number of installs" }).click()
  await page.getByLabel("Install limit").fill("1")
  await page.getByLabel("Label (optional)").fill("QA team")
  await shot(page, "share")
  await page.getByRole("button", { name: "Create link" }).click()
  await expect(page.getByRole("dialog", { name: "Link ready" })).toBeVisible()
  await expect(page.getByAltText("QR code")).toHaveJSProperty("complete", true)
  expect(await page.getByAltText("QR code").evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0)
  await shot(page, "link-ready")
  await page.getByRole("button", { name: "Copy link" }).click()
  link = await page.evaluate(() => navigator.clipboard.readText())
  expect(link).toMatch(/^http:\/\/localhost:8099\/i\/[a-z0-9]{20}$/)
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByText("QA team")).toBeVisible()
})

test("a tester unlocks the link and downloads the app", async ({ browser }) => {
  const phone = await (await browser.newContext(devices["Pixel 7"])).newPage()
  await phone.goto(link)
  await expect(phone.getByRole("heading", { name: "This link needs a password" })).toBeVisible()
  await expect(phone.getByText("Sample App")).toHaveCount(0)
  await phone.getByLabel("Password").fill("nope")
  await phone.getByRole("button", { name: "Continue" }).click()
  await expect(phone.getByRole("alert")).toContainText("isn't right")
  await shot(phone, "phone-password")
  await phone.getByLabel("Password").fill("open sesame")
  await phone.getByRole("button", { name: "Continue" }).click()
  await expect(phone.getByRole("heading", { name: "Sample App" })).toBeVisible()
  await shot(phone, "phone-install")
  const download = phone.waitForEvent("download")
  await phone.getByRole("link", { name: "Download APK" }).click()
  expect((await download).suggestedFilename()).toBe("Sample App-1.0.0-1.apk")
  await phone.goto(link) // the limit of one install is used up
  await expect(phone.getByRole("heading", { name: "isn't available" })).toBeVisible()
})

test("dropping a file on the window uploads a new version", async () => {
  await page.reload()
  await expect(page.getByRole("button", { name: "Show 1 inactive link" })).toBeVisible()
  const data = await page.evaluateHandle((bytes) => {
    const dt = new DataTransfer()
    dt.items.add(new File([Uint8Array.from(atob(bytes), (c) => c.charCodeAt(0))], "classic-2.apk"))
    return dt
  }, readFileSync(apk("classic-2.apk")).toString("base64"))
  await page.dispatchEvent("body", "dragenter", { dataTransfer: data })
  await expect(page.getByText("Drop to upload")).toBeVisible()
  await shot(page, "drop")
  await page.dispatchEvent("body", "drop", { dataTransfer: data })
  await expect(page.getByText("Drop to upload")).toBeHidden()
  await expect(page.getByRole("heading", { name: "1.1.0" })).toBeVisible()
  await page.getByRole("button", { name: /^Dismiss/ }).click()
})

test("notes, links and builds can be changed", async () => {
  await page.getByRole("button", { name: "More actions for version 1.1.0 (2)" }).click()
  await page.getByRole("menuitem", { name: "Edit notes" }).click()
  await page.getByLabel("What changed").fill("New onboarding screens.\nFixes the crash when signing in.")
  await page.getByRole("button", { name: "Save notes" }).click()
  await expect(page.getByText("Fixes the crash")).toBeVisible()

  await page.getByRole("button", { name: "Share version 1.0.0 (1)" }).click()
  await expect(page.getByRole("radio", { name: /Version 1.0.0/ })).toBeChecked()
  await page.getByRole("button", { name: "Create link" }).click()
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByText("Version 1.0.0 (1)")).toBeVisible()
  await shot(page, "app")

  await page.getByRole("button", { name: "More actions for link" }).click()
  await page.getByRole("menuitem", { name: "Turn off" }).click()
  await page.getByRole("button", { name: "Turn off link" }).click()
  await expect(page.getByRole("button", { name: "Show 2 inactive links" })).toBeVisible()

  await page.getByRole("button", { name: "More actions for version 1.0.0 (1)" }).click()
  await page.getByRole("menuitem", { name: "Delete build" }).click()
  await page.getByRole("button", { name: "Delete build" }).click()
  await expect(page.getByRole("heading", { name: "1.0.0" })).toBeHidden()
})

test("a bad file explains what is wrong", async () => {
  const input = page.getByLabel("Choose IPA or APK files")
  await input.setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("hi") })
  await expect(page.getByText("Choose an IPA or APK file.")).toBeVisible()
  await input.setInputFiles({ name: "broken.apk", mimeType: "application/octet-stream", buffer: Buffer.from("not an app") })
  await expect(page.getByLabel("Uploads").getByText("This isn't a valid IPA or APK file.")).toBeVisible()
  await page.getByRole("link", { name: "Apps", exact: true }).click()
  await expect(page.getByRole("heading", { name: "Not ready" })).toBeVisible()
  await shot(page, "apps")
  await page.getByRole("button", { name: "Remove broken.apk" }).click()
  await expect(page.getByRole("heading", { name: "Not ready" })).toBeHidden()
})

test("it works on a phone and in the dark", async () => {
  await page.emulateMedia({ colorScheme: "dark" })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole("button", { name: "Dismiss notes.txt" }).click()
  await page.getByRole("button", { name: "Dismiss broken.apk" }).click()
  await shot(page, "apps-phone-dark")
  await page.getByRole("link", { name: "Sample App" }).click()
  await expect(page.getByRole("heading", { name: "Sample App" })).toBeVisible()
  await shot(page, "app-phone-dark")
  const wider = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(wider, "sideways scrolling").toBe(0)
  await page.setViewportSize({ width: 1200, height: 800 })
  await shot(page, "app-dark")
  await page.emulateMedia({ colorScheme: "light" })
})

test("signing out and in again", async () => {
  await page.getByRole("button", { name: "Ada" }).click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
  await page.getByLabel("Email").fill("ada@example.com")
  await page.getByLabel("Password").fill("wrong password")
  await page.getByRole("button", { name: "Sign in" }).click()
  await expect(page.getByRole("alert")).toContainText("isn't right")
  await shot(page, "sign-in")
  await page.getByLabel("Password").fill("a long password")
  await page.getByRole("button", { name: "Sign in" }).click()
  await expect(page.getByRole("link", { name: "Sample App" })).toBeVisible()
})

test("a large file arrives intact, in several parts", async () => {
  test.setTimeout(150_000) // a real bucket over a home connection takes a while
  const info = test.info()
  const file = info.outputPath("large.apk")
  const padding = info.outputPath("padding")
  copyFileSync(apk("classic-1.apk"), file)
  writeFileSync(padding, randomBytes(36 << 20))
  execFileSync("zip", ["-q", "-0", "-j", file, padding])
  const parts: string[] = []
  page.on("request", (r) => r.method() === "PUT" && parts.push(r.url()))
  const finished = page.waitForResponse((r) => r.url().endsWith("/complete"), { timeout: 90_000 })
  await page.getByLabel("Choose IPA or APK files").setInputFiles(file)
  const { id } = await (await finished).json()
  await expect(page.getByText("Ready to share")).toBeVisible({ timeout: 25_000 })
  expect(new Set(parts).size).toBe(3)
  const build = await (await page.request.get(`/api/v1/builds/${id}`)).json()
  expect(build.sha256).toBe(createHash("sha256").update(readFileSync(file)).digest("hex"))
})

test("deleting an app removes it", async () => {
  await page.getByRole("link", { name: "Sample App" }).click()
  await page.getByRole("button", { name: "More app actions" }).click()
  await page.getByRole("menuitem", { name: "Delete app" }).click()
  await page.getByRole("button", { name: "Delete app" }).click()
  await expect(page.getByRole("heading", { name: "Drop an IPA or APK anywhere" })).toBeVisible()
})
