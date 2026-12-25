import { QueryClient, queryOptions } from "@tanstack/react-query"
import createClient from "openapi-fetch"
import type { components, paths } from "./schema"

export type Session = components["schemas"]["Session"]
export type App = components["schemas"]["App"]
export type Build = components["schemas"]["Build"]
export type Link = components["schemas"]["Link"]
export type Member = components["schemas"]["Member"]
export type Invite = components["schemas"]["Invite"]
export type Token = components["schemas"]["Token"]
export type Group = components["schemas"]["Group"]
export type Tester = components["schemas"]["Tester"]
export type Device = components["schemas"]["Device"]
export type LinkRules = components["schemas"]["LinkRules"]

export const client = createClient<paths>({ baseUrl: window.location.origin })

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

type Problem = { detail?: string; errors?: { message?: string }[] | null }

export function toError(problem: unknown, status: number): ApiError {
  const p = (problem ?? {}) as Problem
  const message = p.errors?.[0]?.message ?? p.detail ?? "The server didn't respond as expected. Try again."
  return new ApiError(message.charAt(0).toUpperCase() + message.slice(1), status)
}

/** Unwraps a response, turning problems into errors with a readable message. */
export async function send<T>(request: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  let result
  try {
    result = await request
  } catch {
    throw new ApiError("Can't reach the server. Check your connection and try again.", 0)
  }
  if (!result.response.ok) {
    // The session ended somewhere else, so go back to the sign-in page.
    if (result.response.status === 401) void queryClient.invalidateQueries({ queryKey: ["session"] })
    throw toError(result.error, result.response.status)
  }
  return result.data as T
}

export const queryClient: QueryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: (count, error) => count < 2 && (!(error instanceof ApiError) || error.status === 0 || error.status >= 500),
    },
  },
})

export const sessionQuery = queryOptions({
  queryKey: ["session"],
  queryFn: () => send(client.GET("/api/v1/session")),
  staleTime: 60_000,
})

export const appsQuery = queryOptions({
  queryKey: ["apps"],
  queryFn: async () => (await send(client.GET("/api/v1/apps"))) ?? [],
})

export const appQuery = (id: string) =>
  queryOptions({
    queryKey: ["apps", id],
    queryFn: () => send(client.GET("/api/v1/apps/{id}", { params: { path: { id } } })),
  })

export const linksQuery = (id: string) =>
  queryOptions({
    queryKey: ["apps", id, "links"],
    queryFn: async () => (await send(client.GET("/api/v1/apps/{id}/links", { params: { path: { id } } }))) ?? [],
  })

export const unfinishedQuery = queryOptions({
  queryKey: ["unfinished"],
  queryFn: async () => (await send(client.GET("/api/v1/unfinished-builds"))) ?? [],
  refetchInterval: (query) => (query.state.data?.some((b) => b.status === "processing") ? 2000 : false),
})

export const membersQuery = queryOptions({
  queryKey: ["members"],
  queryFn: async () => (await send(client.GET("/api/v1/members"))) ?? [],
})

export const invitesQuery = queryOptions({
  queryKey: ["invites"],
  queryFn: async () => (await send(client.GET("/api/v1/invites"))) ?? [],
})

export const tokensQuery = queryOptions({
  queryKey: ["tokens"],
  queryFn: async () => (await send(client.GET("/api/v1/tokens"))) ?? [],
})

export const groupsQuery = queryOptions({
  queryKey: ["groups"],
  queryFn: async () => (await send(client.GET("/api/v1/groups"))) ?? [],
})

export const devicesQuery = queryOptions({
  queryKey: ["devices"],
  queryFn: async () => (await send(client.GET("/api/v1/devices"))) ?? [],
})

export const deviceLinkQuery = queryOptions({
  queryKey: ["device-link"],
  queryFn: async (): Promise<{ url?: string }> => await send(client.GET("/api/v1/device-link")),
})

export const canEdit = (s?: Session) => s?.role !== undefined && s.role !== "viewer"
export const isAdmin = (s?: Session) => s?.role === "owner" || s?.role === "admin"
