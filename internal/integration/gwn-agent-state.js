// gwn-agent-state — opencode plugin that reports per-agent lifecycle state to
// gwn. gwn spawns each agent in its own tmux window with GWN_AGENT_KEY set to
// "<tmux-session>__<tmux-window>"; this plugin writes that agent's current
// state to $XDG_DATA_HOME/gwn/agent-status/<GWN_AGENT_KEY>.json, which gwn
// reads to render idle/working/blocked on the matching agent row.
//
// The JSON "state" field uses gwn's internal vocabulary:
//   running   -> working (green)
//   waiting   -> idle    (grey; done, your turn)
//   attention -> blocked (red)
//
// Installed by `gwn integration install opencode` to
// ~/.config/opencode/plugins/gwn-agent-state.js. If GWN_AGENT_KEY is unset
// (opencode not launched by gwn), the plugin does nothing.
//
// State model: session.idle is authoritative for "the turn is over". Once it
// fires we latch to idle and IGNORE the trailing message.updated events that
// opencode emits a few ms later (those were previously flipping the row back
// to working forever). A new turn is detected by genuine work signals —
// streaming deltas or a tool starting — which unlatch and set working again.

import { mkdir, writeFile } from "node:fs/promises"
import { homedir } from "node:os"
import { join } from "node:path"

function statusDir() {
  const dataHome =
    process.env.XDG_DATA_HOME || join(homedir(), ".local", "share")
  return join(dataHome, "gwn", "agent-status")
}

export const GwnAgentState = async ({ client }) => {
  const key = process.env.GWN_AGENT_KEY
  if (!key) {
    // Not launched by gwn — no window to report against.
    return {}
  }

  const file = join(statusDir(), `${key}.json`)

  const log = async (message, extra) => {
    try {
      await client.app.log({
        body: { service: "gwn-agent-state", level: "info", message, extra },
      })
    } catch {}
  }

  let current = null
  const write = async (state) => {
    if (state === current) return
    current = state
    try {
      await mkdir(statusDir(), { recursive: true })
      await writeFile(file, JSON.stringify({ state, updated: Date.now() }))
      await log("wrote state", { key, state })
    } catch (e) {
      await log("write failed", { key, error: String(e) })
    }
  }

  // Nothing is happening until the user prompts — start idle, not working.
  await write("waiting")
  await log("plugin loaded", { key })

  return {
    event: async ({ event }) => {
      switch (event.type) {
        // Authoritative end-of-turn. Latch to idle; later message.updated
        // events for this same turn must not move us off it.
        case "session.idle":
          await write("waiting")
          break

        // Blocked on a permission prompt, or the session errored.
        case "permission.asked":
        case "session.error":
          await write("attention")
          break

        // Genuine "new work" signals — the model is streaming tokens or a
        // tool is about to run. These start (or resume) a working turn.
        case "message.part.delta":
        case "tool.execute.before":
        case "permission.replied":
          await write("running")
          break

        // Deliberately NOT handled: message.updated / message.part.updated /
        // session.status. Those fire both during and just after a turn
        // (including right after session.idle), so keying "working" off them
        // is what left the row stuck. Work is tracked via deltas/tools above.
      }
    },
  }
}
