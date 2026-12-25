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
import { DevicesPage } from "@/routes/devices"
import { Layout } from "@/routes/layout"
import { TeamPage } from "@/routes/team"
import { TestersPage } from "@/routes/testers"
import { TokensPage } from "@/routes/tokens"

const root = createRootRoute({
  component: Layout,
  notFoundComponent: () => (
    <div className="grid gap-3">
      <h1 className="headline text-4xl">There's nothing here</h1>
      <p>
        <Link to="/" className="font-medium underline decoration-primary decoration-2 underline-offset-4">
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
    createRoute({ getParentRoute: () => root, path: "/team", component: TeamPage }),
    createRoute({ getParentRoute: () => root, path: "/testers", component: TestersPage }),
    createRoute({ getParentRoute: () => root, path: "/devices", component: DevicesPage }),
    createRoute({ getParentRoute: () => root, path: "/tokens", component: TokensPage }),
    // Layout shows these pages itself, because they work without signing in.
    createRoute({ getParentRoute: () => root, path: "/reset", component: () => null }),
    createRoute({ getParentRoute: () => root, path: "/join", component: () => null }),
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
      <Toaster position="bottom-left" theme="system" />
    </QueryClientProvider>
  </StrictMode>,
)
