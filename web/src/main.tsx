import { QueryClientProvider } from "@tanstack/react-query"
import { createRootRoute, createRoute, createRouter, Link, RouterProvider } from "@tanstack/react-router"
import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { Toaster } from "sonner"
import "./index.css"
import { queryClient } from "@/lib/api"
import { AccountPage } from "@/routes/account"
import { AppPage } from "@/routes/app"
import { AppsPage } from "@/routes/apps"
import { Layout } from "@/routes/layout"

const root = createRootRoute({
  component: Layout,
  notFoundComponent: () => (
    <div className="grid gap-3">
      <h1 className="version text-2xl">There's nothing here</h1>
      <p>
        <Link to="/" className="text-primary underline underline-offset-4">
          Go to your apps
        </Link>
      </p>
    </div>
  ),
})

const router = createRouter({
  scrollRestoration: true,
  routeTree: root.addChildren([
    createRoute({ getParentRoute: () => root, path: "/", component: AppsPage }),
    createRoute({
      getParentRoute: () => root,
      path: "/apps/$appId",
      component: AppPage,
      validateSearch: (s: Record<string, unknown>): { share?: string } => (typeof s.share === "string" ? { share: s.share } : {}),
    }),
    createRoute({ getParentRoute: () => root, path: "/account", component: AccountPage }),
  ]),
})

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router
  }
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
      <Toaster position="top-center" theme="system" />
    </QueryClientProvider>
  </StrictMode>,
)
