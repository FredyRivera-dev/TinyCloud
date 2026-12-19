<!-- BEGIN:nextjs-agent-rules -->

# This is NOT the Next.js you know

This version has breaking changes — APIs, conventions, and file structure may all differ from your training data. Read the relevant guide in `node_modules/next/dist/docs/` (resolved from this file's directory; in monorepos the `next` package may not be visible from the repo root) before writing any code. Heed deprecation notices.

This block is written and re-added by `next dev` — verify at `node_modules/next/dist/server/lib/generate-agent-files.js`. Removing it from a diff only re-creates the uncommitted change; committing it with your work keeps the tree clean.

<!-- END:nextjs-agent-rules -->

# TinyCloud frontend agent guide

Next.js 16 App Router, React 19, TypeScript, Tailwind CSS v4 and Zustand. This
package is the operator console of a self-hosted TinyCloud instance; the Go API
lives in `../back-end`.

## Commands

- `npm run dev` starts the app on http://localhost:3000.
- `npm run lint` runs ESLint (Next core-web-vitals plus TypeScript).
- `npx tsc --noEmit` is the typecheck. There is no test runner in this package.
- `npm run build` produces the production build (standalone outside Vercel).

`next.config.ts` rewrites `/api/:path*` to `API_PROXY_TARGET` (default
`http://127.0.0.1:5950`), so the browser always talks to the same origin.

## Layout

- `app/`: App Router routes (`home`, `projects/[id]`, `admin`, `profile`, ...).
- `components/<domain>/`: feature components. `components/ui/` holds the
  shadcn-style primitives; reuse them instead of writing new ones.
- `hooks/`: client data hooks (`usePolling`, `useDeploymentEvents`,
  `useProjectLogs`, ...).
- `lib/api.ts`: the single API client. Add request and response types and
  functions here.
- `lib/auth-store.ts`: persisted Zustand session (token, role decoded from the
  JWT, profile).

## Conventions

- Always call the API through `lib/api.ts`; do not hand-roll `fetch` in
  components. Errors are `ApiRequestError` values with `message`, `status`,
  `code`, `errors` and `warnings`, so render the API message when possible.
- Use `"use client"` only for components that need state, effects, browser APIs
  or event handlers. Route pages stay server components unless they genuinely
  need the client.
- Auth headers come from `authHeaders()` inside `lib/api.ts`; never read the
  token from localStorage in a component.
- Streaming: the SSE endpoints (`/deployments/{id}/events`,
  `/deployments/{id}/build-logs`, `/projects/{id}/logs/stream`) are read with
  `fetch` plus `AbortController`, resume with `Last-Event-ID` or `after`, and
  reconnect with backoff. Keep that contract when touching the hooks.
- Polling: use `usePolling`. It schedules the next tick only after the previous
  call settles, so do not wrap it in another interval.
- Styling: Tailwind v4 utilities plus `cn()` from `lib/utils`; no CSS modules.
  The dark theme is fixed on `<html>`.
- Icons: `iconoir-react` is the main set; some components use
  `lucide-react`. Check what is installed before inventing a name.
- Files: components `PascalCase.tsx`, hooks `useThing.ts`, helpers `camelCase.ts`.

## Gotchas

- This Next.js version is newer than most training data. Read the bundled docs
  in `node_modules/next/dist/docs/` before changing routing, metadata, fonts or
  server/client boundaries.
- Keep the generated `nextjs-agent-rules` block above intact; `next dev`
  rewrites it.
- The API is Go (`../back-end`). If an endpoint is missing, add it there instead
  of mocking data in the UI.
- `API_PROXY_TARGET` is baked into the standalone server at build time in
  Docker, so changing it requires a rebuild.
