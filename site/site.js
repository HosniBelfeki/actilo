// Actilo website: the moving light, the simulated run in the hero, the film,
// the voice sample and the mode switch. No libraries, no requests to others.

const $ = (id) => document.getElementById(id);
const calm = matchMedia("(prefers-reduced-motion: reduce)");

/* ------------------------------------------------ the menu on small screens */

const burger = document.querySelector(".burger");
const sections = $("sections");
if (burger && sections) {
  const show = (open) => {
    burger.setAttribute("aria-expanded", String(open));
    sections.classList.toggle("open", open);
  };
  burger.addEventListener("click", () => show(burger.getAttribute("aria-expanded") !== "true"));
  sections.addEventListener("click", (e) => { if (e.target.closest("a")) show(false); });
  document.addEventListener("click", (e) => { if (!e.target.closest(".nav")) show(false); });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && burger.getAttribute("aria-expanded") === "true") { show(false); burger.focus(); }
  });
}

/* ------------------------------------------------------------ the light

   A tiny WebGL picture (256x160) stretched over the window. It starts as the
   lime aurora of the film, dims while you read, and ends as its green band. */

const FRAGMENT = `
precision highp float;
uniform vec2 size; uniform float t, top, end, narrow;
float glow(vec2 q, vec2 c, vec2 r) { vec2 d = (q - c) / r; return exp(-dot(d, d) * 2.2); }
void main() {
  vec2 q = gl_FragCoord.xy / size; q.y = 1.0 - q.y;
  vec3 col = vec3(0.055, 0.063, 0.078);
  float wave = 0.035 * sin(q.y * 5.0 + t * 0.5) + 0.025 * sin(q.x * 7.0 - t * 0.37);
  float edge = mix(0.54, 0.40, narrow) + 0.03 * sin(t * 0.31);
  float a = clamp(1.0 - (q.x * 0.72 + q.y * 0.62 + wave) / edge, 0.0, 1.0);
  a = smoothstep(0.0, 0.95, a) * top;
  vec3 aurora = mix(vec3(0.61, 0.80, 0.16), vec3(0.03, 0.41, 0.29), smoothstep(0.0, 0.62, q.y));
  col = mix(col, aurora, a);
  float rest = 1.0 - end;
  col += vec3(0.01, 0.10, 0.08) * glow(q, vec2(0.42 + 0.08 * sin(t * 0.23), 0.34), vec2(0.55, 0.60)) * rest;
  col += vec3(0.08, 0.12, 0.02) * glow(q, vec2(0.72 + 0.06 * cos(t * 0.19), 0.74), vec2(0.52, 0.42)) * rest;
  float v = (q.y - 0.66) + (q.x - 0.5) * 0.42 * -1.0 + 0.02 * sin(t * 0.4 + q.x * 3.0);
  col += vec3(0.21, 0.31, 0.11) * exp(-v * v * 26.0) * (0.14 * rest + 1.0 * end);
  float n = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453);
  gl_FragColor = vec4(col + (n - 0.5) / 160.0, 1.0);
}`;

function startLight(canvas) {
  const gl = canvas.getContext("webgl", { antialias: false, alpha: false, powerPreference: "low-power" });
  if (!gl) return; // the CSS gradient behind the canvas stays
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, "attribute vec2 p; void main() { gl_Position = vec4(p, 0.0, 1.0); }"], [gl.FRAGMENT_SHADER, FRAGMENT]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) { canvas.replaceWith(canvas.cloneNode()); return; }
  gl.useProgram(program);
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.bindAttribLocation(program, 0, "p");
  gl.vertexAttribPointer(gl.getAttribLocation(program, "p"), 2, gl.FLOAT, false, 0, 0);
  const at = (name) => gl.getUniformLocation(program, name);
  const u = { size: at("size"), t: at("t"), top: at("top"), end: at("end"), narrow: at("narrow") };
  gl.uniform2f(u.size, canvas.width, canvas.height);

  const clamp = (v) => Math.min(1, Math.max(0, v));
  const draw = (ms) => {
    const y = scrollY, view = innerHeight, left = document.documentElement.scrollHeight - view - y;
    gl.uniform1f(u.t, calm.matches ? 4 : ms / 1000);
    gl.uniform1f(u.top, 1 - clamp(y / (view * 1.1)));
    gl.uniform1f(u.end, 1 - clamp(left / (view * 0.9)));
    gl.uniform1f(u.narrow, innerWidth < 700 ? 1 : 0);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  };
  let last = 0;
  const loop = (ms) => {
    if (ms - last > 32) { last = ms; draw(ms); } // 30 frames a second is enough
    if (!calm.matches) requestAnimationFrame(loop);
  };
  requestAnimationFrame(loop);
  const still = () => { if (calm.matches) draw(0); };
  addEventListener("scroll", still, { passive: true });
  addEventListener("resize", still);
  calm.addEventListener("change", () => requestAnimationFrame(loop));
}
if ($("sky")) startLight($("sky"));

/* ------------------------------------------------------------ the run in the hero */

function startStage(stage) {
  const cursor = $("cursor"), label = $("label"), ask = $("ask"), say = $("say");
  const chips = [...document.querySelectorAll("[data-play]")];
  const REQUEST = { pdf: "Export this report as a PDF", mail: "Email the report to the team" };
  let run = 0; // a new run cancels the one before it
  let answer = null;

  const flag = (name, on) => stage.toggleAttribute(`data-${name}`, on);
  class Cancelled extends Error {}
  const pause = (id, ms) => new Promise((ok, no) => setTimeout(() => (id === run ? ok() : no(new Cancelled())), calm.matches ? Math.min(ms, 350) : ms));

  const place = (x, y) => {
    cursor.style.setProperty("--x", `${x}px`);
    cursor.style.setProperty("--y", `${y}px`);
  };
  const point = (target, text) => {
    const a = target.getBoundingClientRect(), b = stage.getBoundingClientRect();
    label.textContent = text;
    place(a.left - b.left + a.width * 0.6, a.top - b.top + a.height * 0.6);
    // Keep the label inside the stage on small screens.
    const over = a.left - b.left + a.width * 0.6 + 46 + label.offsetWidth - b.width;
    label.style.marginLeft = over > 0 ? `${-over}px` : "";
  };
  const click = (target) => {
    cursor.classList.remove("click");
    void cursor.offsetWidth; // restart the press animation
    cursor.classList.add("click");
    target.classList.add("hit");
  };
  const typeInto = async (id, el, text, ms) => {
    el.textContent = "";
    for (const ch of text) { el.textContent += ch; await pause(id, calm.matches ? 0 : ms); }
  };
  const reset = (scene) => {
    for (const el of stage.querySelectorAll(".hit")) el.classList.remove("hit");
    for (const f of ["menu", "toast", "ask", "busy"]) flag(f, false);
    stage.dataset.scene = scene;
    label.textContent = "";
    label.style.marginLeft = "";
    $("subject").textContent = "Quarterly report";
    $("mailtext").textContent = "Hi all, here is the quarterly report.";
  };

  async function play(scene) {
    const id = ++run;
    answer?.(null);
    reset(scene);
    chips.forEach((c) => c.setAttribute("aria-pressed", String(c.dataset.play === scene)));
    try {
      ask.classList.add("typing");
      say.textContent = "Listening";
      await typeInto(id, ask, REQUEST[scene], 34);
      ask.classList.remove("typing");
      flag("busy", true);
      say.textContent = "Planning";
      await pause(id, 650);
      await (scene === "pdf" ? exportPdf(id) : sendMail(id));
    } catch (err) {
      if (!(err instanceof Cancelled)) throw err;
    }
  }

  async function exportPdf(id) {
    say.textContent = "Step 1: opening the File menu";
    point($("t-file"), "Clicking File"); await pause(id, 850);
    click($("t-file")); flag("menu", true); await pause(id, 500);
    say.textContent = "Step 2: exporting as PDF";
    point($("t-export"), "Clicking Export as PDF"); await pause(id, 900);
    click($("t-export")); await pause(id, 550);
    flag("menu", false); label.textContent = "";
    finish("Done. Your report is saved as a PDF.", "Saved: report.pdf");
  }

  async function sendMail(id) {
    say.textContent = "Step 1: writing the email";
    $("subject").textContent = ""; $("mailtext").textContent = "";
    await pause(id, 500);
    point($("t-subject"), "Typing"); await pause(id, 700);
    await typeInto(id, $("subject"), "Quarterly report", 30);
    await typeInto(id, $("mailtext"), "Hi all, here is the quarterly report.", 22);
    await pause(id, 250);
    point($("t-send"), "Needs your OK"); await pause(id, 800);
    $("t-send").classList.add("hit");
    say.textContent = "Your turn: Actilo is waiting for you";
    flag("ask", true);
    const yes = await new Promise((ok) => { answer = ok; });
    answer = null;
    if (id !== run) throw new Cancelled();
    flag("ask", false);
    if (!yes) {
      $("t-send").classList.remove("hit");
      flag("busy", false);
      label.textContent = "";
      say.textContent = "Stopped. You said no, so nothing was sent.";
      return;
    }
    say.textContent = "Clicking Send"; label.textContent = "Clicking Send";
    click($("t-send")); await pause(id, 600);
    label.textContent = "";
    finish("Done. Sent to the team, after your OK.", "Sent");
  }

  function finish(text, toast) {
    flag("busy", false);
    $("toast-text").textContent = toast;
    flag("toast", true);
    say.textContent = text;
  }

  place(stage.clientWidth * 0.72, 330); // waits beside the windows
  $("allow").addEventListener("click", () => answer?.(true));
  $("deny").addEventListener("click", () => answer?.(false));
  chips.forEach((c) => c.addEventListener("click", () => {
    void play(c.dataset.play);
    const box = stage.getBoundingClientRect();
    if (box.top < 0 || box.top > innerHeight * 0.6) stage.scrollIntoView({ block: "center", behavior: calm.matches ? "auto" : "smooth" });
  }));

  // Play once when the stage comes into view, never on its own again.
  const seen = new IntersectionObserver((entries) => {
    if (!entries.some((e) => e.isIntersecting)) return;
    seen.disconnect();
    if (run === 0) void play("pdf");
  }, { threshold: 0.35 });
  seen.observe(stage);
}
if ($("stage")) startStage($("stage"));

/* ------------------------------------------------------------ film */

if ($("film")) {
  const film = $("film"), button = $("play");
  film.controls = false;
  button.hidden = false;
  button.addEventListener("click", () => { film.play().catch(() => { film.controls = true; }); });
  film.addEventListener("play", () => { film.controls = true; button.hidden = true; $("sample")?.pause(); });
}

/* ------------------------------------------------------------ the recorded demos

   One at a time, chosen with the tabs. The steps beside the video light up when
   they happen in it (data-at, in seconds). Without this script they are all
   listed with the browser's own controls. */

function startDemos(takes) {
  const tabs = [...document.querySelectorAll('.tabs [role="tab"]')];
  const list = tabs.map((tab) => {
    const take = $(tab.getAttribute("aria-controls"));
    return { tab, take, video: take.querySelector("video"), hold: take.querySelector(".hold"), marks: [...take.querySelectorAll("[data-at]")] };
  });
  let active = list[0], wanted = !calm.matches, visible = false;

  const light = ({ video, marks }, all = false) => {
    const now = all ? Infinity : video.currentTime;
    const on = marks.filter((m) => Number(m.dataset.at) <= now);
    marks.forEach((m) => {
      m.classList.toggle("on", on.includes(m));
      m.classList.toggle("now", !all && m === on.at(-1));
    });
  };
  const apply = () => {
    const { video, hold } = active;
    if (wanted && visible) video.play().catch((err) => { if (err.name !== "AbortError") { wanted = false; apply(); } });
    else video.pause();
    hold.textContent = wanted ? "Pause" : "Play";
  };
  const choose = (next, byHand) => {
    for (const d of list) {
      const on = d === next;
      d.take.hidden = !on;
      d.tab.setAttribute("aria-selected", String(on));
      d.tab.tabIndex = on ? 0 : -1;
      if (!on) d.video.pause();
    }
    active = next;
    if (byHand) { wanted = !calm.matches; active.video.currentTime = 0; }
    light(active, !wanted); // at rest the poster shows the result, so all the steps are done
    apply();
  };

  for (const d of list) {
    d.video.controls = false;
    d.hold.hidden = false;
    d.hold.addEventListener("click", () => { wanted = !wanted; apply(); });
    d.video.addEventListener("timeupdate", () => light(d));
    d.tab.addEventListener("click", () => choose(d, true));
    d.tab.addEventListener("keydown", (e) => {
      const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
      if (!step) return;
      e.preventDefault();
      const next = list[(list.indexOf(d) + step + list.length) % list.length];
      choose(next, true);
      next.tab.focus();
    });
  }
  document.querySelector(".tabs").hidden = false;
  takes.classList.add("ready");
  choose(active, false);
  new IntersectionObserver((entries) => { visible = entries.at(-1).isIntersecting; apply(); }, { threshold: 0.3 }).observe(takes);
}
if ($("takes")) startDemos($("takes"));

/* ------------------------------------------------------------ voice sample */

if ($("hear")) {
  const button = $("hear"), audio = $("sample"), wave = document.querySelector(".wave");
  // Loudness of the sample, measured from the file itself.
  const WAVE = [7, 45, 77, 37, 7, 7, 7, 7, 7, 54, 100, 81, 35, 97, 36, 24, 58, 78, 48, 40, 7, 57, 67, 54, 11, 7, 7, 7, 7, 54, 73, 29, 76, 67, 64, 25, 7, 7, 7, 7, 70, 60, 54, 12, 29, 70, 73, 18, 44, 14, 7, 7, 7, 7, 7, 7];
  const bars = WAVE.map((h) => {
    const bar = document.createElement("i");
    bar.style.height = `${h}%`;
    wave.append(bar);
    return bar;
  });
  const show = () => {
    const done = audio.duration ? audio.currentTime / audio.duration : 0;
    bars.forEach((bar, i) => bar.classList.toggle("past", i / bars.length < done));
    if (!audio.paused) requestAnimationFrame(show);
  };
  const set = (on) => {
    button.classList.toggle("on", on);
    button.setAttribute("aria-label", on ? "Pause the voice sample" : "Play the voice sample");
  };
  button.addEventListener("click", () => { if (audio.paused) audio.play().catch(() => set(false)); else audio.pause(); });
  audio.addEventListener("play", () => { set(true); $("film")?.pause(); show(); });
  audio.addEventListener("pause", () => set(false));
  audio.addEventListener("ended", () => { audio.currentTime = 0; set(false); show(); });
}

/* ------------------------------------------------------------ modes and download */

for (const radio of document.querySelectorAll('input[name="mode"]')) {
  radio.addEventListener("change", () => { $("mode-view").dataset.mode = radio.value; });
  if (radio.checked) $("mode-view").dataset.mode = radio.value;
}

{
  const ua = navigator.userAgent;
  const os = /Android|iPhone|iPad|Mobile/.test(ua) ? "" : /Windows/.test(ua) ? "windows" : /Macintosh/.test(ua) ? "macos" : /Linux/.test(ua) ? "linux" : "";
  const card = os && document.querySelector(`[data-os="${os}"]`);
  if (card) {
    card.classList.add("mine");
    $("get").textContent = `Download for ${card.querySelector("h3").textContent}`;
  }
}
