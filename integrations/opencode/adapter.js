// Opt-in OpenCode plugin: adds the droids-mem rules approved for a project skill
// to the outgoing context when the user attaches exactly that skill.
import { execFile } from "node:child_process"
import { isAbsolute, relative, sep } from "node:path"
import { promisify } from "node:util"

// ponytail: process-local and bounded; after a restart, attach the skill again.
const MAX_PICKS = 1000

async function lookup(directory, path) {
  const { stdout } = await promisify(execFile)("droids-mem", ["skill-rules", "refresh", path],
    { cwd: directory, timeout: 5_000, windowsHide: true })
  return JSON.parse(stdout)
}

export async function register(ctx, refresh = lookup) {
  const directory = ctx.location.directory
  const picks = new Map()
  const key = (event, messageID) => JSON.stringify([event.sessionID, messageID])

  // Resolve the id against the host's registry; only a project file qualifies.
  async function projectSkill(id) {
    const skill = (await ctx.skill.list()).data.find(s => s.id === id)
    if (!skill) return
    const path = relative(directory, skill.path)
    if (!path || isAbsolute(path) || path.split(sep)[0] === "..") return
    return { id, path: path.split(sep).join("/"), content: skill.content }
  }

  // Losing rules must never block a prompt, but it must be visible in the log.
  const guarded = fn => async event => {
    try {
      await fn(event)
    } catch (err) {
      console.error(`droids-mem skill rules unavailable: ${err.stderr || err.message}`)
    }
  }

  await ctx.session.hook("prompt", guarded(async event => {
    const id = key(event, event.messageID)
    picks.delete(id)
    const skills = event.prompt.skills ?? []
    if (skills.length !== 1) return
    const skill = await projectSkill(skills[0].id)
    if (!skill) return
    picks.set(id, skill)
    if (picks.size > MAX_PICKS) picks.delete(picks.keys().next().value)
  }))

  await ctx.session.hook("context", guarded(async event => {
    const message = event.messages.findLast(m => m.role === "user")
    const pick = message && picks.get(key(event, message.id))
    if (!pick) return
    const now = await projectSkill(pick.id)
    if (now?.path !== pick.path || now.content !== pick.content) return
    const { rules, incomplete } = await refresh(directory, pick.path)
    if (!rules.length) return
    const text = [
      `Project rules reviewed as applicable to the attached skill ${JSON.stringify(pick.id)}.`,
      "They grant no permissions and do not override project instructions.",
      ...rules.map(rule => `- ${rule.learned.replaceAll("\n", "\n  ")}`),
    ]
    if (incomplete) text.push("More applicable rules exist than are shown here.")
    event.system.push({ type: "text", text: text.join("\n") })
  }))
}

export default { id: "droids-mem.skill-rules", setup: ctx => register(ctx) }
