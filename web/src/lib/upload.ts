import { client, send, toError, type Build } from "./api"

const PARALLEL = 3
const ATTEMPTS = 4

type Part = { number: number; size: number; url: string }

/** Sends one part and returns its ETag. XHR is used because fetch can't report upload progress. */
function putPart(part: Part, body: Blob, signal: AbortSignal, onProgress: (bytes: number) => void): Promise<string> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    const abort = () => xhr.abort()
    const finish = (run: () => void) => {
      signal.removeEventListener("abort", abort)
      run()
    }
    xhr.open("PUT", part.url)
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    xhr.onload = () =>
      finish(() => {
        const etag = xhr.getResponseHeader("ETag")
        if (xhr.status < 200 || xhr.status > 299) reject(new PartError(`Storage refused the upload (${xhr.status}).`, xhr.status < 500))
        else if (!etag) reject(new PartError("Storage didn't confirm the upload. If you use a bucket, its CORS rule must expose the ETag header.", true))
        else resolve(etag)
      })
    xhr.onerror = () => finish(() => reject(new PartError("The connection to storage failed. If you use a bucket, check that its CORS rule allows this address.", false)))
    xhr.onabort = () => finish(() => reject(new DOMException("Cancelled", "AbortError")))
    if (signal.aborted) return xhr.onabort(new ProgressEvent("abort"))
    signal.addEventListener("abort", abort)
    xhr.send(body)
  })
}

class PartError extends Error {
  constructor(
    message: string,
    readonly final: boolean,
  ) {
    super(message)
  }
}

export const isCancelled = (e: unknown) => e instanceof DOMException && e.name === "AbortError"

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** Uploads a file in parts, a few at a time, retrying parts that fail. Progress goes from 0 to 1. */
export async function uploadFile(file: File, signal: AbortSignal, onProgress: (fraction: number) => void): Promise<Build> {
  const upload = await send(client.POST("/api/v1/uploads", { body: { fileName: file.name, sizeBytes: file.size } }))
  const parts = upload.parts ?? []
  const path = { id: upload.id }
  const etags: string[] = []
  const sent = parts.map(() => 0)
  const offsets = parts.map((_, i) => parts.slice(0, i).reduce((sum, p) => sum + p.size, 0))
  // One failed part stops the others.
  const stop = new AbortController()
  const either = AbortSignal.any([signal, stop.signal])

  async function sendPart(i: number) {
    const part = parts[i]!
    const body = file.slice(offsets[i], offsets[i]! + part.size)
    for (let attempt = 1; ; attempt++) {
      try {
        etags[i] = await putPart(part, body, either, (bytes) => {
          sent[i] = bytes
          onProgress(sent.reduce((a, b) => a + b, 0) / file.size)
        })
        return
      } catch (e) {
        sent[i] = 0
        if (isCancelled(e) || attempt === ATTEMPTS || (e instanceof PartError && e.final)) throw e
        await wait(500 * 2 ** attempt)
      }
    }
  }

  try {
    let next = 0
    await Promise.all(
      Array.from({ length: Math.min(PARALLEL, parts.length) }, async () => {
        while (next < parts.length) await sendPart(next++)
      }),
    )
    signal.throwIfAborted()
    return await send(
      client.POST("/api/v1/uploads/{id}/complete", {
        params: { path },
        body: { parts: parts.map((p, i) => ({ number: p.number, etag: etags[i]! })) },
      }),
    )
  } catch (e) {
    stop.abort()
    void client.DELETE("/api/v1/uploads/{id}", { params: { path } }).catch(() => {})
    throw e
  }
}

/** Waits until the server has read the file. */
export async function waitForBuild(id: string, signal: AbortSignal): Promise<Build> {
  for (let delay = 400; ; delay = Math.min(delay * 1.5, 4000)) {
    signal.throwIfAborted()
    const result = await client.GET("/api/v1/builds/{id}", { params: { path: { id } } }).catch(() => undefined)
    if (result?.data && result.data.status !== "processing") return result.data
    if (result && !result.response.ok && result.response.status < 500) throw toError(result.error, result.response.status)
    await wait(delay)
  }
}
