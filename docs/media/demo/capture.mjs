// Renders demo.html frame by frame in headless Chrome and saves PNGs.
// Usage: node capture.mjs <chrome.exe> <demo.html> <out dir> [fps] [seconds]
// No packages: Node 22's fetch and WebSocket talk to Chrome's DevTools port.
import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const [chromePath, htmlPath, outDir, fpsArg = "12", secArg = "12"] = process.argv.slice(2);
if (!chromePath || !htmlPath || !outDir) {
  console.error("usage: node capture.mjs <chrome> <demo.html> <out dir> [fps] [seconds]");
  process.exit(2);
}
const fps = Number(fpsArg), seconds = Number(secArg), port = 9333;
const profile = join(tmpdir(), `actilo-capture-${process.pid}`);
mkdirSync(outDir, { recursive: true });

const chrome = spawn(chromePath, [
  "--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`,
  "--hide-scrollbars", "--force-device-scale-factor=1", "--window-size=1280,720",
  "--allow-file-access-from-files", "--no-first-run", "--no-default-browser-check", "about:blank",
], { stdio: "ignore" });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ws, seq = 0;
const pending = new Map();
function send(method, params = {}) {
  const id = ++seq;
  ws.send(JSON.stringify({ id, method, params }));
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
}

try {
  let target;
  for (let i = 0; i < 50 && !target; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
      target = list.find((t) => t.type === "page");
    } catch { await sleep(200); }
  }
  if (!target) throw new Error("Chrome did not open a debugging port");

  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  ws.onmessage = (ev) => {
    const msg = JSON.parse(ev.data);
    const p = msg.id && pending.get(msg.id);
    if (!p) return;
    pending.delete(msg.id);
    msg.error ? p.reject(new Error(msg.error.message)) : p.resolve(msg.result);
  };

  await send("Page.enable");
  await send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 720, deviceScaleFactor: 1, mobile: false });
  await send("Page.navigate", { url: pathToFileURL(htmlPath).href });
  await sleep(1500); // fonts and styles

  const frames = Math.round(fps * seconds);
  for (let i = 0; i < frames; i++) {
    const t = i / fps;
    await send("Runtime.evaluate", { expression: `render(${t})`, awaitPromise: true });
    const shot = await send("Page.captureScreenshot", { format: "png" });
    writeFileSync(join(outDir, `f${String(i).padStart(4, "0")}.png`), Buffer.from(shot.data, "base64"));
  }
  console.log(`captured ${frames} frames at ${fps} fps`);
} catch (err) {
  console.error("capture failed:", err.message);
  process.exitCode = 1;
} finally {
  try { ws?.close(); } catch {}
  chrome.kill();
  await sleep(500);
  try { rmSync(profile, { recursive: true, force: true }); } catch {}
}
