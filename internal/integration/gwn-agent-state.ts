// gwn-agent-state — OpenCode V2 TUI plugin that reports per-window state and
// open session tabs to gwn, and listens on a local Unix socket so gwn can
// focus a specific session tab when jumping to it.
//
// Installed by `gwn integration install opencode` to
// ~/.config/opencode/plugins/gwn-agent-state/tui.ts. If GWN_AGENT_KEY is unset
// (opencode not launched by gwn), the plugin does nothing.

import { Plugin } from "@opencode/plugin/tui"
import { createHash } from "node:crypto"
import { mkdir, rename, unlink, writeFile } from "node:fs/promises"
import { createServer } from "node:net"
import { homedir, tmpdir } from "node:os"
import { join } from "node:path"

type AgentState = "running" | "waiting" | "attention"

function statusDir(): string {
  const dataHome =
    process.env.XDG_DATA_HOME || join(homedir(), ".local", "share")
  return join(dataHome, "gwn", "agent-status")
}

function socketPathFor(key: string): string {
  const hash = createHash("sha256").update(key).digest("hex").slice(0, 12)
  return join(tmpdir(), `gwn-${hash}.sock`)
}

function tabSessionID(entry: unknown): string {
  if (typeof entry === "string") return entry
  if (entry && typeof entry === "object") {
    const obj = entry as { sessionID?: unknown; id?: unknown }
    if (typeof obj.sessionID === "string") return obj.sessionID
    if (typeof obj.id === "string") return obj.id
  }
  return ""
}

function statusToState(status: unknown): AgentState | null {
  if (typeof status === "string") {
    if (status === "busy" || status === "running" || status === "retry") {
      return "running"
    }
    return null
  }
  if (status && typeof status === "object") {
    const type = (status as { type?: unknown }).type
    if (type === "busy" || type === "running" || type === "retry") {
      return "running"
    }
  }
  return null
}

function aggregateState(states: AgentState[]): AgentState {
  if (states.includes("attention")) return "attention"
  if (states.includes("running")) return "running"
  return "waiting"
}

export default Plugin.define({
  id: "gwn.agent-state",
  setup(context) {
    const key = process.env.GWN_AGENT_KEY
    if (!key) return

    const dir = statusDir()
    const file = join(dir, `${key}.json`)
    const sockPath = socketPathFor(key)
    const sessionStates = new Map<string, AgentState>()

    let lastSnapshot = ""
    let writing = false
    let pending = false
    let closed = false

    const computeSessionState = (id: string): AgentState => {
      try {
        const perms = context.data.session.permission.list(id) ?? []
        if (perms.length > 0) return "attention"
      } catch {}
      try {
        const loc = context.location ?? context.data.location.default()
        const forms = context.data.session.form.list(id, loc) ?? []
        if (forms.length > 0) return "attention"
      } catch {}
      try {
        const live = statusToState(context.data.session.status(id))
        if (live) return live
      } catch {}
      return sessionStates.get(id) ?? "waiting"
    }

    const collect = () => {
      let activeID = ""
      try {
        const route = context.ui.router.current() as
          | { sessionID?: string; sessionId?: string; id?: string; data?: { sessionID?: string } }
          | undefined
        activeID =
          route?.sessionID ||
          route?.sessionId ||
          route?.data?.sessionID ||
          (typeof route?.id === "string" && route.id.startsWith("ses_") ? route.id : "")
      } catch {}

      let ids: string[] = []
      const activeFromTab = new Set<string>()
      try {
        if (context.ui.tabs.enabled()) {
          for (const entry of context.ui.tabs.list() as unknown[]) {
            const id = tabSessionID(entry)
            if (!id) continue
            ids.push(id)
            if (
              entry &&
              typeof entry === "object" &&
              (entry as { active?: unknown }).active === true
            ) {
              activeFromTab.add(id)
            }
          }
        }
      } catch {}
      if (ids.length === 0 && activeID) {
        ids = [activeID]
      }

      const sessions = ids.map((id) => {
        let title = ""
        try {
          title = context.data.session.get(id)?.title ?? ""
        } catch {}
        return {
          id,
          title,
          state: computeSessionState(id),
          active: id === activeID || activeFromTab.has(id),
        }
      })

      const state = aggregateState(sessions.map((s) => s.state))
      return { state, socket: sockPath, sessions }
    }

    const flush = async () => {
      if (closed) return
      if (writing) {
        pending = true
        return
      }
      writing = true
      try {
        const snap = collect()
        const serialized = JSON.stringify(snap)
        if (serialized !== lastSnapshot) {
          lastSnapshot = serialized
          await mkdir(dir, { recursive: true })
          const tmp = `${file}.tmp`
          await writeFile(
            tmp,
            JSON.stringify({ ...snap, updated: Date.now() }),
          )
          await rename(tmp, file)
        }
      } catch {
      } finally {
        writing = false
        if (pending && !closed) {
          pending = false
          void flush()
        }
      }
    }

    const server = createServer((conn) => {
      let buf = ""
      conn.setEncoding("utf8")
      conn.on("data", (chunk: string) => {
        buf += chunk
        const nl = buf.indexOf("\n")
        if (nl === -1) return
        const line = buf.slice(0, nl).trim()
        try {
          const msg = JSON.parse(line) as { focus?: unknown }
          if (typeof msg.focus === "string" && msg.focus.length > 0) {
            if (context.ui.tabs.enabled()) {
              context.ui.tabs.focus(msg.focus)
            } else {
              context.ui.router.navigate({
                type: "session",
                sessionID: msg.focus,
              })
            }
            conn.end('{"ok":true}\n')
            void flush()
            return
          }
          conn.end('{"ok":false,"error":"invalid_request"}\n')
        } catch {
          conn.end('{"ok":false,"error":"invalid_json"}\n')
        }
      })
    })
    server.on("error", () => {})

    void unlink(sockPath)
      .catch(() => {})
      .then(() => {
        if (!closed) {
          try {
            server.listen(sockPath)
          } catch {}
        }
      })

    const stopEvents = context.data.listen((event: unknown) => {
      const details = (
        event as { details?: { type?: string; data?: Record<string, unknown> } }
      )?.details
      const type = details?.type
      if (!type) return
      const data = details?.data
      const sid =
        (typeof data?.sessionID === "string" && data.sessionID) ||
        (typeof data?.sessionId === "string" && data.sessionId) ||
        ""

      if (sid) {
        switch (type) {
          case "permission.asked":
          case "form.created":
          case "session.execution.failed":
          case "session.error":
            sessionStates.set(sid, "attention")
            break
          case "session.execution.started":
          case "session.step.started":
          case "session.text.delta":
          case "session.reasoning.delta":
          case "session.tool.called":
          case "permission.replied":
          case "form.replied":
            sessionStates.set(sid, "running")
            break
          case "session.idle":
          case "session.execution.succeeded":
          case "session.execution.interrupted":
            sessionStates.set(sid, "waiting")
            break
        }
      }

      switch (type) {
        case "permission.asked":
        case "permission.replied":
        case "form.created":
        case "form.replied":
        case "form.cancelled":
        case "session.created":
        case "session.renamed":
        case "session.deleted":
        case "session.idle":
        case "session.execution.started":
        case "session.execution.succeeded":
        case "session.execution.failed":
        case "session.execution.interrupted":
        case "session.error":
          void flush()
          break
      }
    })

    // Sync local UI changes (tab open/close/focus) that don't emit server events.
    const timer = setInterval(() => {
      void flush()
    }, 1000)

    void flush()

    return () => {
      closed = true
      clearInterval(timer)
      stopEvents()
      try {
        server.close()
      } catch {}
      void unlink(sockPath).catch(() => {})
    }
  },
})
