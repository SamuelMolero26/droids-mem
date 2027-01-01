import assert from "node:assert/strict"
import { test } from "node:test"
import { register } from "./adapter.js"

test("only the current explicit registered project attachment supplies rules", async () => {
  const hooks = {}
  const skill = { id: "check", path: "/fixture/.opencode/skills/check/SKILL.md", content: "Inspect." }
  const calls = []
  const ctx = {
    location: { directory: "/fixture" },
    skill: { list: async () => ({ data: [skill] }) },
    session: { hook: async (name, fn) => { hooks[name] = fn } },
  }
  await register(ctx, async (directory, path) => {
    calls.push([directory, path])
    return { rules: [{ learned: "Read the evidence." }], incomplete: false }
  })
  const messages = []
  async function prompt(...ids) {
    const event = { sessionID: "fixture", messageID: String(messages.length),
      prompt: { text: "mention check", skills: ids.map(id => ({ id })) },
      metadata: { selectedForSpike: ["check"] } }
    await hooks.prompt(event)
    messages.push({ id: event.messageID, role: "user", metadata: event.metadata })
    return context()
  }
  async function context() {
    const system = []
    await hooks.context({ sessionID: "fixture", messages, system })
    return JSON.stringify(system)
  }
  assert.equal(await prompt(), "[]")
  assert.equal(await prompt("check", "other"), "[]")
  assert.equal(await prompt("unknown"), "[]")
  assert.match(await prompt("check"), /Read the evidence/)
  assert.deepEqual(calls, [["/fixture", ".opencode/skills/check/SKILL.md"]])
  assert.doesNotMatch(JSON.stringify(messages), /Read the evidence/)
  skill.content = "Replaced."
  assert.equal(await context(), "[]")
  assert.equal(await prompt(), "[]")
  skill.path = "/global/skills/check/SKILL.md"
  assert.equal(await prompt("check"), "[]")
  assert.equal(calls.length, 1)
})

test("a queued prompt, overflow and a failed lookup stay within their own turn", async t => {
  const hooks = {}
  const logged = t.mock.method(console, "error", () => {})
  const skill = { id: "check", path: "/fixture/.opencode/skills/check/SKILL.md", content: "Inspect." }
  let refresh = async () => ({ rules: [{ learned: "First line.\nSecond line." }], incomplete: true })
  await register({
    location: { directory: "/fixture" },
    skill: { list: async () => ({ data: [skill] }) },
    session: { hook: async (name, fn) => { hooks[name] = fn } },
  }, (...args) => refresh(...args))
  const admit = (messageID, ...ids) => hooks.prompt(
    { sessionID: "a", messageID, prompt: { text: "", skills: ids.map(id => ({ id })) } })
  const context = async (sessionID = "a") => {
    const system = []
    await hooks.context({ sessionID, system,
      messages: [{ id: "1", role: "user" }, { role: "assistant" }, { role: "tool" }] })
    return system
  }
  await admit("1", "check")
  await admit("2") // queued while message 1 is still running
  const [part] = await context()
  assert.equal(part.type, "text")
  assert.match(part.text, /- First line\.\n  Second line\.\nMore applicable rules exist/)
  assert.deepEqual(await context("b"), [])
  refresh = async () => { throw new Error("offline") }
  assert.deepEqual(await context(), [])
  assert.match(logged.mock.calls[0].arguments[0], /offline/)
})
