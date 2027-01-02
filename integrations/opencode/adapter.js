// Opt-in OpenCode plugin: adds the droids-mem rules approved for a project skill
// next to that skill's text, whether the user attached it or the model picked it.
import { execFile } from "node:child_process"
import { isAbsolute, relative, sep } from "node:path"
import { promisify } from "node:util"

// ponytail: process-local and bounded; after a restart, attach the skill again.
const MAX_USES = 1000

async function lookup(directory, path) {
  const { stdout } = await promisify(execFile)("droids-mem", ["skill-rules", "refresh", path],
    { cwd: directory, timeout: 5_000, windowsHide: true })
  return JSON.parse(stdout)
}

export async function register(ctx, refresh = lookup) {
  const directory = ctx.location.directory
  // Rules per skill use, looked up once. Changing text the model has already
  // seen, or the system prompt, makes the provider reprocess the whole chat.
  const uses = new Map()
  const key = (event, id) => JSON.stringify([event.sessionID, id])
  const log = text => console.error(`droids-mem: ${text}`)

  // Losing rules must never block a prompt, but it must be visible in the log.
  async function approved(id) {
    try {
      // Resolve the id against the host's registry; only a project file qualifies.
      const skill = (await ctx.skill.list()).data.find(s => s.id === id)
      if (!skill || !isAbsolute(skill.path)) return
      const path = relative(directory, skill.path)
      if (isAbsolute(path) || path.split(sep)[0] === "..") return
      const { rules, needs_review } = await refresh(directory, path.split(sep).join("/"))
      if (needs_review?.length) log(`rules for ${path} need a new skill-rules review: ${needs_review.join(", ")}`)
      return { id, rules: rules.map(rule => rule.text) }
    } catch (err) {
      log(`skill rules unavailable: ${err.stderr || err.message}`)
    }
  }

  function use(id, skillIDs) {
    if (!uses.has(id)) uses.set(id, Promise.all(skillIDs.map(approved)))
    if (uses.size > MAX_USES) uses.delete(uses.keys().next().value)
    return uses.get(id)
  }

  await ctx.session.hook("prompt", async event => {
    const id = key(event, event.messageID)
    uses.delete(id)
    const skills = event.prompt.skills ?? []
    if (skills.length) await use(id, skills.map(s => s.id))
  })

  await ctx.session.hook("context", async event => {
    const shown = new Set()
    // A rule stays where it first appears in this request; later uses skip it.
    const render = bundles => {
      const lines = bundles.flatMap(bundle => {
        const label = bundles.length > 1 ? `${JSON.stringify(bundle?.id)}: ` : ""
        return bundle?.rules.filter(rule => !shown.has(rule) && shown.add(rule)).map(rule => `- ${label}${rule}`) ?? []
      })
      return lines.length ? ["Approved rules:", ...lines].join("\n") : ""
    }
    const calls = new Map()
    try {
      for (const message of event.messages) {
        if (message.role === "user" && uses.has(key(event, message.id))) {
          const text = render(await uses.get(key(event, message.id)))
          if (text) message.content = [...message.content, { type: "text", text }]
        } else if (message.role === "assistant") {
          for (const part of message.content) {
            if (part.type === "tool-call" && part.name === "skill") calls.set(part.id, part.input?.id)
          }
        } else if (message.role === "tool") {
          const content = []
          for (const part of message.content) {
            const loaded = part.name === "skill" && part.result?.type === "text" && calls.get(part.id)
            const text = loaded ? render(await use(key(event, part.id), [loaded])) : ""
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
