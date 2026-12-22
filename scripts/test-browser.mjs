// Runs in the browser image (scripts/test-browser.sh): starts the Playwright
// MCP server with the command of the managed config, as OpenCode does, and
// lets it open a page of a web server in the container.
import { spawn } from "node:child_process"
import { createServer } from "node:http"
import { mkdtempSync, readdirSync, readFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { createInterface } from "node:readline"

const config = readFileSync("/etc/opencode/opencode.jsonc", "utf8")
const command = JSON.parse(/"command":\s*(\["playwright-mcp"[^\]]*\])/.exec(config)[1])

// the text and the title come from a script: the page has to run, not only load
const page = `<!doctype html><button onclick="document.title = 'clicked'; this.textContent = 'sum ' + 6 * 7">add</button>`
const web = createServer((_, res) => res.setHeader("content-type", "text/html").end(page))
await new Promise((ready) => web.listen(0, "127.0.0.1", ready))

const cwd = mkdtempSync(join(tmpdir(), "project-"))
const mcp = spawn(command[0], command.slice(1), { cwd, stdio: ["pipe", "pipe", "inherit"] })
const waiting = new Map()
createInterface({ input: mcp.stdout }).on("line", (line) => {
  const answer = JSON.parse(line)
  waiting.get(answer.id)?.(answer)
})
mcp.on("exit", (code) => fail(`playwright-mcp ended (${code})`))
setTimeout(() => fail("no result after 90 seconds"), 90_000)

function fail(why) {
  console.error(`FAIL  ${why}`)
  process.exit(1)
}

let id = 0
async function request(method, params) {
  const answer = new Promise((done) => waiting.set(++id, done))
  mcp.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n")
  const { result, error } = await answer
  if (error || result.isError) fail(`${method} ${params.name ?? ""}: ${JSON.stringify(error ?? result.content)}`)
  return result
}

async function tool(name, args, want) {
  const { content } = await request("tools/call", { name, arguments: args })
  const text = content.map((c) => c.text ?? "").join("\n")
  if (want && !want.test(text)) fail(`${name}: no ${want} in\n${text}`)
  console.log(`ok    ${name}`)
  return text
}

await request("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "test", version: "1" } })
mcp.stdin.write(JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }) + "\n")
await tool("browser_navigate", { url: `http://127.0.0.1:${web.address().port}/` })
const [, ref] = /button "add".*?\[ref=(\w+)\]/.exec(await tool("browser_snapshot", {}, /button "add"/))
await tool("browser_click", { element: "add", target: ref })
await tool("browser_snapshot", {}, /button "sum 42"/)
await tool("browser_take_screenshot", { filename: "page.png" })
const files = readdirSync(cwd, { recursive: true })
if (!files.some((f) => f.endsWith("page.png"))) fail(`no screenshot: ${files}`)
console.log("the browser of the image works")
process.exit(0)
