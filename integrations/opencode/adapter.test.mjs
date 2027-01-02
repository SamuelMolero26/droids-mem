import assert from "node:assert/strict"
import { test } from "node:test"
import { register } from "./adapter.js"

// A host with two project skills, one home skill and one built into OpenCode.
async function host(refresh) {
  const hooks = {}
  const lookups = []
  const skills = ["check", "audit"].map(id => ({ id, path: `/fixture/.opencode/skills/${id}/SKILL.md` }))
  skills.push({ id: "mine", path: "/home/me/skills/mine/SKILL.md" }, { id: "report", path: "skill://report/SKILL.md" })
  await register({
    location: { directory: "/fixture" },
    skill: { list: async () => ({ data: skills }) },
    session: { hook: async (name, fn) => { hooks[name] = fn } },
  }, async (directory, path) => {
    lookups.push(path)
    return refresh(path)
  })
  const chat = []
  return {
    chat, lookups,
    async prompt(...ids) {
      const id = `msg_${chat.length}`
      await hooks.prompt({ sessionID: "s", messageID: id, prompt: { text: "use check", skills: ids.map(id => ({ id })) } })
      chat.push({ id, role: "user", content: [{ type: "text", text: "use check" }] })
      return id
    },
    modelPicks(id, result = { type: "text", value: "Skill text." }) {
      const call = `call_${chat.length}`
      chat.push({ id: `msg_${chat.length}`, role: "assistant", content: [{ type: "tool-call", id: call, name: "skill", input: { id } }] })
      chat.push({ role: "tool", content: [{ type: "tool-result", id: call, name: "skill", result }] })
    },
    // The host builds a fresh copy of the chat for every model request.
    async request(sessionID = "s") {
      const event = { sessionID, system: [], messages: structuredClone(chat) }
      await hooks.context(event)
      assert.deepEqual(event.system, [], "a changing system prompt makes the provider reprocess the whole chat")
      return event.messages
    },
  }
}

const bundle = (...texts) => ({ rules: texts.map(text => ({ text })), needs_review: [], needs_review_total: 0 })
const count = (messages, text) => JSON.stringify(messages).split(text).length - 1

test("rules sit beside an attached skill and never change earlier messages", async () => {
  const h = await host(() => bundle("Read the evidence."))
  await h.prompt()
  const before = await h.request()
  await h.prompt("check")
  const attached = await h.request()
  assert.deepEqual(attached.slice(0, 1), before)
  assert.equal(attached[1].content.at(-1).text, "Approved rules:\n- Read the evidence.")
  for (let i = 0; i < 20; i++) h.modelPicks("check")
  await h.request()
  assert.deepEqual(h.lookups, [".opencode/skills/check/SKILL.md"], "one lookup per prompt, however often the skill loads")
  await h.prompt()
  assert.deepEqual((await h.request()).slice(0, 2), attached)
  assert.equal(h.lookups.length, 2)
  assert.equal(count(h.chat, "evidence"), 0, "nothing is saved in the transcript")
})

test("rules follow a skill the model picks itself", async () => {
  const h = await host(() => bundle("Read the evidence."))
  await h.prompt()
  h.modelPicks("check")
  const messages = await h.request()
  assert.equal(messages[2].content[0].result.value, "Skill text.\n\nApproved rules:\n- Read the evidence.")
  await h.request()
  assert.equal(h.lookups.length, 1)
  h.modelPicks("audit", { type: "error", value: "denied" })
  assert.equal(count(await h.request(), "evidence"), 1)
  assert.equal(h.lookups.length, 1, "a skill that failed to load gets no rules")
})

test("a rule already in the chat is not repeated", async () => {
  const h = await host(path => path.includes("audit") ? bundle("Shared rule.", "Audit rule.") : bundle("Shared rule."))
  await h.prompt("check", "audit")
  await h.prompt("check")
  h.modelPicks("audit")
  const messages = await h.request()
  assert.equal(messages[0].content.length, 2, "one block for all attachments to this message")
  assert.equal(messages[0].content[1].text, 'Approved rules:\n- "check": Shared rule.\n- "audit": Audit rule.')
  assert.equal(count(messages, "Shared rule."), 1)
  assert.equal(count(messages, "Audit rule."), 1)
  // Compaction drops old messages: the newest use carries the rules again.
  h.chat.splice(0, 1)
  const compacted = await h.request()
  assert.equal(count(compacted, "Shared rule."), 1)
  assert.equal(count(compacted, "Audit rule."), 1)
})

test("a withdrawn rule leaves the whole chat at the next prompt", async () => {
  let rules = ["Use tabs.", "Ask first."]
  const h = await host(() => bundle(...rules))
  await h.prompt("check")
  h.modelPicks("check")
  assert.equal(count(await h.request(), "Use tabs."), 1)
  rules = ["Use spaces.", "Ask first."]
  await h.prompt()
  const messages = await h.request()
  assert.equal(count(messages, "Use tabs."), 0, "the agent must not read both versions")
  assert.equal(count(messages, "Use spaces."), 1)
  assert.equal(count(messages, "Ask first."), 1)
})

test("only project skills in the same session get rules", async () => {
  const h = await host(() => bundle("Read the evidence."))
  await h.prompt()
  await h.prompt("mine", "report", "unknown")
  h.modelPicks("mine")
  assert.equal(count(await h.request(), "evidence"), 0)
  assert.deepEqual(h.lookups, [])
  await h.prompt("check")
  assert.equal(count(await h.request("another"), "evidence"), 0)
})

test("withdrawn approvals and failures are reported without blocking", async t => {
  const logged = t.mock.method(console, "error", () => {})
  let refresh = () => ({ ...bundle("Ask first."), needs_review: ["mem_1", "mem_2"], needs_review_total: 2 })
  const h = await host(path => refresh(path))
  await h.prompt("check")
  assert.equal((await h.request())[0].content.at(-1).text, "Approved rules:\n- Ask first.")
  await h.request()
  const warnings = logged.mock.calls.map(call => call.arguments[0])
  assert.equal(warnings.filter(message => /skills\/check\/SKILL\.md.*mem_1, mem_2/.test(message)).length, 1)
  await h.prompt()
  await h.request()
  assert.equal(logged.mock.callCount(), 1, "the same warning is logged once")
  refresh = () => { throw new Error("offline") }
  await h.prompt("audit")
  assert.equal((await h.request())[2].content.length, 1)
  assert.match(logged.mock.calls.at(-1).arguments[0], /offline/)
})
