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

type Mail = { To: string; Subject: string; Text: string; HTML: string; Unsubscribe: string }

/** Waits for an email to an address and returns it with the link behind its button. */
async function mailTo(to: string, subject: string): Promise<Mail & { link: string }> {
  let mail: Mail | undefined
  await expect
    .poll(async () => {
      const all = (await (await fetch("http://localhost:8098/mail")).json()) as Mail[] | null
      mail = all?.findLast((m) => m.To === to && m.Subject.includes(subject))
      return mail !== undefined
    })
    .toBe(true)
  return { ...mail!, link: /^http\S+$/m.exec(mail!.Text)![0] }
}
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
  await page.getByRole("navigation").getByRole("link", { name: "Apps" }).click()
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

test("a teammate joins with an invite and gets only their role", async ({ browser }) => {
  await page.getByRole("link", { name: "Team" }).click()
  await page.getByRole("button", { name: "Invite someone" }).click()
  await page.getByLabel("Who is it for?").fill("Ben")
  await page.getByLabel("Role", { exact: true }).selectOption("viewer")
  await shot(page, "invite")
  await page.getByRole("button", { name: "Create invite" }).click()
  const url = await page.getByLabel("Invite link").inputValue()
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByRole("heading", { name: "Open invites" })).toBeVisible()

  const ben = await (await browser.newContext({ viewport: { width: 390, height: 844 } })).newPage()
  await ben.goto(url)
  await expect(ben.getByRole("heading", { name: "Join Acme Mobile" })).toBeVisible()
  await shot(ben, "join")
  await ben.getByLabel("Your name").fill("Ben")
  await ben.getByLabel("Email").fill("ben@example.com")
  await ben.getByLabel("Password").fill("bens long password")
  await ben.getByRole("button", { name: "Join" }).click()
  await expect(ben.getByRole("link", { name: "Sample App" })).toBeVisible()
  await expect(ben.getByRole("button", { name: "Upload build" })).toHaveCount(0)
  await ben.getByRole("link", { name: "Sample App" }).click()
  await expect(ben.getByRole("heading", { name: "1.1.0" })).toBeVisible()
  await expect(ben.getByRole("button", { name: "Share", exact: false })).toHaveCount(0)
  await ben.getByRole("button", { name: "Ben" }).click()
  await expect(ben.getByRole("menuitem", { name: "API tokens" })).toHaveCount(0)
  await ben.keyboard.press("Escape")
  await expect(ben.getByRole("link", { name: "Testers" })).toHaveCount(0)
  await ben.getByRole("link", { name: "Team" }).click()
  await expect(ben.getByText("ada@example.com")).toBeVisible()
  await expect(ben.getByRole("button", { name: "Invite someone" })).toHaveCount(0)

  await page.reload()
  await expect(page.getByRole("heading", { name: "Open invites" })).toHaveCount(0)
  await page.getByLabel("Role of Ben").selectOption("developer")
  await expect(page.getByText("Ben is now a developer")).toBeVisible()
  await page.getByLabel("Role of Ada").selectOption("admin")
  await expect(page.getByText("at least one owner")).toBeVisible()
  await expect(page.getByLabel("Role of Ada")).toHaveValue("owner")
  await shot(page, "team")
  await ben.goto("/")
  await expect(ben.getByRole("button", { name: "Upload build" })).toBeVisible()

  await page.getByRole("button", { name: "Remove Ben" }).click()
  await page.getByRole("button", { name: "Remove", exact: true }).click()
  await expect(page.getByText("ben@example.com")).toHaveCount(0)
  await ben.goto("/")
  await expect(ben.getByRole("heading", { name: "Sign in" })).toBeVisible()
  await ben.goto(url)
  await ben.reload()
  await expect(ben.getByRole("heading", { name: "This invite doesn't work" })).toBeVisible()
  await shot(ben, "invite-used")
  // A new link pasted into the same tab only changes the part after "#".
  await page.getByRole("button", { name: "Invite someone" }).click()
  await page.getByLabel("Who is it for?").fill("Ben again")
  await page.getByRole("button", { name: "Create invite" }).click()
  await ben.goto(await page.getByLabel("Invite link").inputValue())
  await expect(ben.getByRole("heading", { name: "Join Acme Mobile" })).toBeVisible()
  await page.getByRole("button", { name: "Done" }).click()
  await ben.context().close()
})

test("a script uploads with an API token", async ({ playwright }) => {
  await page.getByRole("button", { name: "Ada" }).click()
  await page.getByRole("menuitem", { name: "API tokens" }).click()
  await page.getByRole("button", { name: "Create token" }).click()
  await page.getByLabel("Name", { exact: true }).fill("GitHub Actions")
  await shot(page, "token-form")
  // The secret is shown once, so it has to stay on screen even if the list behind it can't refresh.
  const list = (url: URL) => url.pathname === "/api/v1/tokens"
  await page.route(list, (r) => (r.request().method() === "GET" ? r.abort() : r.continue()))
  await page.getByRole("dialog").getByRole("button", { name: "Create token" }).click()
  await page.waitForTimeout(4500) // longer than all the retries
  const token = await page.getByLabel("Token", { exact: true }).inputValue()
  await page.unroute(list)
  await shot(page, "token-created")
  await page.getByRole("button", { name: "Done" }).click()
  await page.reload()
  await expect(page.getByText("Never used")).toBeVisible()
  const script = await playwright.request.newContext({ baseURL: "http://localhost:8099", extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  const upload = await script.put("/api/v1/builds?fileName=ci.apk", { data: readFileSync(apk("classic-2.apk")) })
  expect(upload.status()).toBe(201)
  await page.reload()
  await expect(page.getByText("Last used just now")).toBeVisible()
  await shot(page, "tokens")
  await page.getByRole("button", { name: "Delete token GitHub Actions" }).click()
  await page.getByRole("button", { name: "Delete token", exact: true }).click()
  await expect(page.getByText("No tokens yet")).toBeVisible()
  expect((await script.get("/api/v1/apps")).status()).toBe(401)
  await page.getByRole("link", { name: "Acme Mobile" }).click()
})

test("a tester group gets an email and opens the app", async ({ browser }) => {
  await page.getByRole("link", { name: "Testers" }).click()
  await page.getByRole("button", { name: "Create group" }).click()
  await page.getByLabel("Group name").fill("QA")
  await page.getByRole("dialog").getByRole("button", { name: "Create group" }).click()
  await page.getByRole("button", { name: "Add testers to QA" }).click()
  await page.getByLabel("Email addresses").fill("nonsense\ncleo@example.com")
  await page.getByRole("button", { name: "Add 2 testers" }).click()
  await expect(page.getByRole("alert")).toContainText('"nonsense" isn\'t an email address')
  await page.getByLabel("Email addresses").fill("Cleo Diaz <cleo@example.com>\ndan@example.com")
  await shot(page, "add-testers")
  await page.getByRole("button", { name: "Add 2 testers" }).click()
  await expect(page.getByText("Cleo Diaz")).toBeVisible()

  await page.getByRole("link", { name: "Apps" }).click()
  await page.getByRole("link", { name: "Sample App" }).click()
  await page.getByRole("button", { name: "Share latest" }).click()
  await page.getByLabel("Who can open it").selectOption({ label: "Only testers in QA (2)" })
  await expect(page.getByRole("switch", { name: "Ask for a password" })).toHaveCount(0)
  await expect(page.getByRole("switch", { name: "Email them about every new build" })).toBeChecked()
  await shot(page, "share-group")
  await page.getByRole("button", { name: "Create link" }).click()
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByText("Only for QA")).toBeVisible()

  const mail = await mailTo("cleo@example.com", "is ready to test")
  const phone = await (await browser.newContext(devices["Pixel 7"])).newPage()
  if (process.env.SHOTS) {
    await phone.setContent(mail.HTML)
    await phone.screenshot({ path: `${process.env.SHOTS}/email.png` })
  }
  await phone.goto(mail.link.split("#")[0]!)
  await expect(phone.getByRole("heading", { name: "for invited testers" })).toBeVisible()
  await shot(phone, "phone-invited")
  await phone.getByLabel("Email").fill("cleo@example.com")
  await phone.getByRole("button", { name: "Send me a link" }).click()
  await expect(phone.getByRole("heading", { name: "Check your email" })).toBeVisible()
  await phone.goto((await mailTo("cleo@example.com", "sign-in link")).link) // pasted into the same tab
  await expect(phone.getByRole("heading", { name: "Sample App" })).toBeVisible()
  expect(phone.url()).not.toContain("#")
  const download = phone.waitForEvent("download")
  await phone.getByRole("link", { name: "Download APK" }).click()
  await download
  await phone.goto(mail.Unsubscribe)
  await phone.getByRole("button", { name: "Stop emails" }).click()
  await expect(phone.getByRole("heading", { name: "won't get more emails" })).toBeVisible()
  await shot(phone, "phone-unsubscribed")
  await phone.context().close()

  await page.getByRole("link", { name: "Testers" }).click()
  await page.reload()
  await expect(page.getByText(/Installed Sample App .* just now, emails turned off/)).toBeVisible()
  await shot(page, "testers")
  await page.getByRole("button", { name: "Remove dan@example.com" }).click()
  await page.getByRole("button", { name: "Remove", exact: true }).click()
  await expect(page.getByText("dan@example.com")).toHaveCount(0)
})

test("devices are collected and exported for Apple", async () => {
  await fetch("http://localhost:8098/device?udid=00008150-000A1B2C3D4E001E&name=Cleo", { method: "POST" })
  await page.getByRole("link", { name: "Devices" }).click()
  await page.getByRole("button", { name: "Create link" }).click()
  const url = await page.getByLabel("Registration link", { exact: true }).inputValue()
  await expect(page.getByAltText("QR code")).toHaveJSProperty("complete", true)
  await shot(page, "devices")
  const download = page.waitForEvent("download")
  await page.getByRole("button", { name: "Export 1 new" }).click()
  const file = await (await download).path()
  expect(readFileSync(file, "utf8")).toBe("Device ID\tDevice Name\tDevice Platform\n00008150-000A1B2C3D4E001E\tCleo (iPhone 17)\tios\n")
  await expect(page.getByRole("button", { name: "Export 1 new" })).toHaveCount(0)
  await page.getByRole("button", { name: "Turn off" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Turn off" }).click()
  await expect(page.getByRole("button", { name: "Create link" })).toBeVisible()
  expect((await page.request.get(url)).status()).toBe(404)

  // A build that leaves the device out says so.
  const ipa = Buffer.from(await (await fetch("http://localhost:8098/ipa?device=SOMEONE-ELSE")).arrayBuffer())
  await page.getByRole("link", { name: "Apps" }).click()
  await page.getByLabel("Choose IPA or APK files").setInputFiles({ name: "harbor.ipa", mimeType: "application/octet-stream", buffer: ipa })
  await expect(page.getByText("Ready to share")).toBeVisible()
  await page.getByRole("button", { name: /^Dismiss/ }).click()
  await page.getByRole("link", { name: "Harbor" }).click()
  await expect(page.getByText("1 registered device can't install this build")).toBeVisible()
  await shot(page, "app-ios")
  await page.getByRole("link", { name: "Apps" }).click()
})

test("a forgotten password can be replaced", async ({ browser }) => {
  const other = await (await browser.newContext()).newPage()
  await other.goto("/")
  await other.getByRole("button", { name: "Forgot your password?" }).click()
  await other.getByLabel("Email").fill("ada@example.com")
  await other.getByRole("button", { name: "Send link" }).click()
  await expect(other.getByRole("heading", { name: "Check your email" })).toBeVisible()
  await other.goto((await mailTo("ada@example.com", "new ShipBeta password")).link)
  await other.getByLabel("New password").fill("a different password")
  await shot(other, "reset")
  await other.getByRole("button", { name: "Change password" }).click()
  await expect(other.getByRole("heading", { name: "Password changed" })).toBeVisible()
  await other.getByRole("button", { name: "Sign in" }).click()
  await other.getByLabel("Email").fill("ada@example.com")
  await other.getByLabel("Password").fill("a different password")
  await other.getByRole("button", { name: "Sign in" }).click()
  await expect(other.getByRole("link", { name: "Sample App" })).toBeVisible()
  await other.context().close()

  await page.reload() // the old session ended
  await page.getByLabel("Email").fill("ada@example.com")
  await page.getByLabel("Password").fill("a different password")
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
  await expect(page.getByRole("heading", { name: "Apps" })).toBeVisible()
  await expect(page.getByRole("link", { name: "Harbor" })).toBeVisible()
  await expect(page.getByRole("link", { name: "Sample App" })).toHaveCount(0)
})
