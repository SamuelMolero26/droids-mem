// Opt-in OpenCode plugin: adds the droids-mem rules approved for a project skill
// next to that skill's text, whether the user attached it or the model picked it.
import { execFile } from "node:child_process"
import { isAbsolute, relative, sep } from "node:path"
import { promisify } from "node:util"

// ponytail: process-local and bounded; after a restart, attach the skill again.
const MAX_MESSAGES = 1000

async function lookup(directory, path) {
  const { stdout } = await promisify(execFile)("droids-mem", ["skill-rules", "refresh", path],
    { cwd: directory, timeout: 5_000, windowsHide: true })
  return JSON.parse(stdout)
}

export async function register(ctx, refresh = lookup) {
  const directory = ctx.location.directory
  // Skills attached to a message: a model request does not say.
  const attached = new Map()
  // What each skill's rules are now, by session. Looked up once per user prompt
  // and used for the whole chat, so a withdrawn rule also leaves old messages.
  // Unchanged rules give unchanged text, which the provider does not reprocess.
  const approvals = new Map()
  const key = (event, id) => JSON.stringify([event.sessionID, id])
  const logged = new Set()

  // Losing rules must never block a prompt, but it must be visible in the log.
  function log(text) {
    if (!logged.has(text)) console.error(`droids-mem: ${text}`)
    logged.add(text)
  }

  async function approved(id) {
    try {
      // Resolve the id against the host's registry; only a project file qualifies.
      const skill = (await ctx.skill.list()).data.find(s => s.id === id)
      if (!skill || !isAbsolute(skill.path)) return []
      const path = relative(directory, skill.path)
      if (isAbsolute(path) || path.split(sep)[0] === "..") return []
      const { rules, needs_review, needs_review_total } = await refresh(directory, path.split(sep).join("/"))
      if (needs_review_total) log(`${needs_review_total} rules for ${path} need a new skill-rules review: ${needs_review.join(", ")}`)
      return rules.map(rule => rule.text)
    } catch (err) {
      log(`skill rules unavailable: ${err.stderr || err.message}`)
      return []
    }
  }

  await ctx.session.hook("prompt", async event => {
    approvals.delete(event.sessionID)
    const skills = (event.prompt.skills ?? []).map(s => s.id)
    if (skills.length) attached.set(key(event, event.messageID), skills)
    if (attached.size > MAX_MESSAGES) attached.delete(attached.keys().next().value)
  })

  await ctx.session.hook("context", async event => {
    if (!approvals.has(event.sessionID)) approvals.set(event.sessionID, new Map())
    const current = approvals.get(event.sessionID)
    const shown = new Set()
    // A rule stays where it first appears in this request; later uses skip it.
    async function render(skills) {
      const lines = []
      for (const id of skills) {
        if (!current.has(id)) current.set(id, approved(id))
        for (const rule of await current.get(id)) {
          if (shown.has(rule)) continue
          shown.add(rule)
          lines.push(`- ${skills.length > 1 ? `${JSON.stringify(id)}: ` : ""}${rule}`)
        }
      }
      return lines.length ? ["Approved rules:", ...lines].join("\n") : ""
    }
    const calls = new Map()
    try {
      for (const message of event.messages) {
        if (message.role === "user") {
          const text = await render(attached.get(key(event, message.id)) ?? [])
          if (text) message.content = [...message.content, { type: "text", text }]
        } else if (message.role === "assistant") {
          for (const part of message.content) {
            if (part.type === "tool-call" && part.name === "skill") calls.set(part.id, part.input?.id)
          }
        } else if (message.role === "tool") {
          const content = []
          for (const part of message.content) {
            const loaded = part.name === "skill" && part.result?.type === "text" && calls.get(part.id)
            const text = loaded ? await render([loaded]) : ""
            content.push(text
              ? { ...part, result: { ...part.result, value: `${part.result.value}\n\n${text}` } }
              : part)
          }
          message.content = content
        }
      }
    } catch (err) {
      log(`skill rules unavailable: ${err.message}`)
    }
  })
}

export default { id: "droids-mem.skill-rules", setup: ctx => register(ctx) }
