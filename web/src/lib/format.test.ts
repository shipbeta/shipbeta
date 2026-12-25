import { describe, expect, it } from "vitest"
import type { Build, Link } from "./api"
import { ago, buildLabel, fileSize, linkRules, splitAddresses } from "./format"

const now = Date.parse("2026-12-25T12:00:00Z")
const build = (b: Partial<Build>) => ({ version: "1.2.0", buildNumber: "10", ...b }) as Build
const link = (l: Partial<Link>) => ({ status: "active", hasPassword: false, installCount: 0, ...l }) as Link

describe("format", () => {
  it("shows sizes", () => {
    expect(fileSize(10)).toBe("1 KB")
    expect(fileSize(15_315_256)).toBe("15.3 MB")
    expect(fileSize(2_500_000_000)).toBe("2.50 GB")
  })
  it("shows recent times in words", () => {
    expect(ago("2026-12-25T11:59:50Z", now)).toBe("just now")
    expect(ago("2026-12-25T11:55:00Z", now)).toMatch(/5 minutes ago/)
    expect(ago("2026-12-30T12:00:00Z", now)).toMatch(/in 5 days/)
    expect(ago("2026-11-01T00:00:00Z", now)).toMatch(/2026/)
  })
  it("doesn't repeat a version that equals its build number", () => {
    expect(buildLabel(build({}))).toBe("1.2.0 (10)")
    expect(buildLabel(build({ version: "7", buildNumber: "7" }))).toBe("7")
  })
  it("describes link rules", () => {
    expect(linkRules(link({ installCount: 1 }))).toEqual(["1 install"])
    expect(linkRules(link({ hasPassword: true, installLimit: 20, installCount: 3 }))).toEqual(["Password", "3 of 20 installs"])
  })
  it("splits pasted addresses", () => {
    expect(splitAddresses(' a@x.io, Ben <b@x.io>;c@x.io\n\n"Diaz, Cleo" <d@x.io>\n')).toEqual(["a@x.io", "Ben <b@x.io>", "c@x.io", '"Diaz, Cleo" <d@x.io>'])
    expect(splitAddresses(" ,\n")).toEqual([])
  })
})
