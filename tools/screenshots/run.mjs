#!/usr/bin/env node
// Takes the README screenshots (docs/screenshots/<name>-light.png and
// -dark.png) from a server build of Moraina, which serves the real interface
// and the real Go services over HTTP, scanning a generated demo folder
// (tools/demofs). .github/workflows/screenshots.yml runs it in CI.
//
//   node tools/screenshots/run.mjs [--demo /home/demo] [--out docs/screenshots]
//                                  [--app path/to/moraina-server | --url http://localhost:34115]
//
// Without --app or --url it builds the server (go build -tags server) into a
// temporary folder; frontend/dist must be built first (npm run build in
// frontend). Without --url it starts the server itself, with a throwaway
// config folder, scanning --demo, which is generated first if it does not
// exist or is empty: then with a baseline scan from three weeks earlier in
// the config folder, which the "Grew most" shot compares with (a demo
// folder generated beforehand has none, and that shot is skipped). A
// server given with --url must have autosave off for that shot (see main).
//
// The shots come out the same on every run, so that the workflow opens a
// pull request only when the interface changed: the demo folder's times
// count back from a fixed day (DEMO_DAY), the server's clock stands still
// at DEMO_NOW (MORAINA_FAKE_NOW) and so does the page's (Playwright's
// clock), and the scan's and duplicate search's durations, which vary from
// run to run, are shown as a fixed figure (steadyDurations).

import { spawn, execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { chromium } from "playwright";
import sharp from "sharp";

const repo = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

const { values: opts } = parseArgs({
  options: {
    demo: { type: "string", default: process.env.MORAINA_DEMO_DIR ?? "/home/demo" },
    out: { type: "string", default: join(repo, "docs", "screenshots") },
    app: { type: "string" },
    url: { type: "string" },
    port: { type: "string", default: "34115" },
    only: { type: "string" },
  },
});

/** The day the demo folder's times count back from (demofs -now). */
const DEMO_DAY = "2026-06-15";
/** The time the server's and the page's clocks stand still at. */
const DEMO_NOW = `${DEMO_DAY}T12:00:00Z`;
/** Shown for every duration (steadyDurations). */
const STEADY_DURATION = "1.2 s";

/** The browser window: a laptop-sized window, rendered at 2x for sharp text. */
const VIEWPORT = { width: 1440, height: 900 };
const SCALE = 2;
/** A Linux browser, so that the app names things as on Linux (Trash, Files). */
const USER_AGENT =
  "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36";
/** Holds still what would differ between runs: transitions, the caret, scrollbars. */
const STILL_CSS = `
*, *::before, *::after {
  transition: none !important;
  animation-duration: 0s !important;
  animation-delay: 0s !important;
  caret-color: transparent !important;
}
::-webkit-scrollbar { display: none; }
`;

const log = (...a) => console.log("[shots]", ...a);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function isEmptyDir(dir) {
  return !existsSync(dir) || (statSync(dir).isDirectory() && readdirSync(dir).length === 0);
}

/** Builds the server binary into dir, returns its path. */
function buildServer(dir) {
  if (!existsSync(join(repo, "frontend", "dist", "index.html"))) {
    throw new Error("frontend/dist is not built: run `npm ci && npm run build` in frontend first");
  }
  const exe = join(dir, process.platform === "win32" ? "moraina-server.exe" : "moraina-server");
  log("building the server:", exe);
  execFileSync("go", ["build", "-tags", "server", "-o", exe, "."], { cwd: repo, stdio: "inherit" });
  return exe;
}

/** Starts the server scanning demo; resolves with the process once /health answers. */
async function startServer(exe, demo, port, configDir) {
  const env = {
    ...process.env,
    MORAINA_CONFIG_DIR: configDir,
    MORAINA_FAKE_NOW: DEMO_NOW,
    // Wails reads these in server mode.
    WAILS_SERVER_HOST: "localhost",
    WAILS_SERVER_PORT: port,
  };
  const proc = spawn(exe, ["--scan", demo], { env, stdio: ["ignore", "inherit", "inherit"] });
  let exited = null;
  proc.on("exit", (code) => {
    exited = code ?? -1;
  });
  const url = `http://localhost:${port}`;
  for (let i = 0; i < 100; i++) {
    if (exited !== null) {
      throw new Error(`the server exited with ${exited}`);
    }
    try {
      const res = await fetch(`${url}/health`);
      if (res.ok) {
        return { proc, url };
      }
    } catch {
      // Not listening yet.
    }
    await sleep(200);
  }
  proc.kill();
  throw new Error("the server did not answer on " + url);
}

/**
 * Replaces the durations the page shows ("in 0.8 s" in the status bar and
 * the duplicates summary), which differ between runs, with STEADY_DURATION.
 */
async function steadyDurations(page) {
  await page.evaluate((steady) => {
    // React renders "in " and the duration as separate text nodes.
    const duration = /^(\d+ ms|\d+\.\d s|\d+ min \d+ s|\d+ h \d+ min)$/;
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      if (duration.test(n.data.trim()) && /\bin\s*$/.test(n.previousSibling?.textContent ?? "")) {
        n.data = n.data.replace(n.data.trim(), steady);
      }
    }
  }, STEADY_DURATION);
}

/** Puts the shot in a window frame: rounded corners and a soft shadow on transparent. */
async function frame(png, file, dark) {
  const { width, height } = await sharp(png).metadata();
  const radius = 10 * SCALE;
  const pad = 28 * SCALE;
  const mask = Buffer.from(
    `<svg width="${width}" height="${height}"><rect width="${width}" height="${height}" rx="${radius}" ry="${radius}"/></svg>`,
  );
  const rounded = await sharp(png)
    .composite([{ input: mask, blend: "dest-in" }])
    .png()
    .toBuffer();
  // A hairline around the window: dark on a light shot, light on a dark
  // one, so the window's edge shows on either page.
  const border = Buffer.from(
    `<svg width="${width}" height="${height}"><rect x="0.5" y="0.5" width="${width - 1}" height="${height - 1}" rx="${radius}" ry="${radius}" fill="none" stroke="${dark ? "rgba(255,255,255,0.16)" : "rgba(0,0,0,0.18)"}" stroke-width="${SCALE}"/></svg>`,
  );
  const W = width + pad * 2;
  const H = height + pad * 2;
  const shadow = Buffer.from(
    `<svg width="${W}" height="${H}"><defs><filter id="s" x="-20%" y="-20%" width="140%" height="140%"><feGaussianBlur stdDeviation="${9 * SCALE}"/></filter></defs>` +
      `<rect x="${pad}" y="${pad + 6 * SCALE}" width="${width}" height="${height}" rx="${radius}" fill="rgba(0,0,0,0.30)" filter="url(#s)"/></svg>`,
  );
  await sharp({ create: { width: W, height: H, channels: 4, background: { r: 0, g: 0, b: 0, alpha: 0 } } })
    .composite([
      { input: shadow, left: 0, top: 0 },
      { input: rounded, left: pad, top: pad },
      { input: border, left: pad, top: pad },
    ])
    // Quality 100: at 90 the quantizer, short of palette entries for the
    // shadow's alpha levels, dithered the flat background of some dark
    // shots into a tinted pattern. Dithering stays on: without it the
    // command palette's blurred backdrop bands. Full colour would be about
    // twice the size.
    .png({ palette: true, quality: 100, effort: 10, compressionLevel: 9 })
    .toFile(file);
}

/** The app's page, with helpers for the shots. */
function app(page) {
  const views = page.getByRole("tablist", { name: "Views" });
  const helpers = {
    async view(name) {
      const tab = views.getByRole("tab", { name, exact: true });
      if (await tab.count()) {
        await tab.click();
      } else {
        await page.getByRole("button", { name: "More", exact: true }).click();
        await page.getByRole("menuitem", { name }).click();
      }
      await sleep(400);
    },
    /** The tree row named name (a folder or file of the scan). */
    row(name) {
      return page.getByRole("treeitem", {
        name: new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} Actions`),
      });
    },
    async select(name) {
      await helpers.row(name).getByText(name, { exact: true }).click();
      await sleep(200);
    },
    async expand(name) {
      const row = helpers.row(name);
      if ((await row.getAttribute("aria-expanded")) !== "true") {
        await row.getByText(name, { exact: true }).dblclick();
      }
      await sleep(200);
    },
    /** Moves the pointer off the page's controls, so no hover shows. */
    async rest() {
      await page.mouse.move(700, 12);
      await sleep(150);
    },
  };
  return helpers;
}

/** The shots: name and how to set the page up for it. */
const SHOTS = [
  {
    name: "overview",
    async setup(a) {
      // Projects open in the tree, the whole home folder in the treemap
      // (selecting a folder shows it in the details).
      await a.view("Treemap");
      await a.expand("Projects");
      await a.expand("web-dashboard");
      await a.select(opts.demo);
    },
  },
  {
    name: "largest-files",
    async setup(a) {
      await a.select(opts.demo);
      await a.view("Largest files");
    },
  },
  { name: "file-types", setup: (a) => a.view("File types") },
  { name: "age", setup: (a) => a.view("Age") },
  { name: "cleanup", setup: (a) => a.view("Cleanup") },
  {
    name: "duplicates",
    async setup(a, page) {
      await a.view("Duplicates");
      const find = page.getByRole("button", { name: "Find duplicates" });
      if (await find.count()) {
        await find.click();
      }
      // Done when the Stop button has gone.
      const stop = page.getByRole("button", { name: "Stop", exact: true });
      await stop.waitFor({ state: "detached", timeout: 300_000 });
      // Once more, so that the summary's "read" figure is the same on every
      // run: a first search may share the hash cache with one the page
      // started on its own, and reads more or less depending on timing;
      // a second one finds every hash cached.
      await page.getByRole("button", { name: "Search again" }).click();
      await sleep(300);
      await stop.waitFor({ state: "detached", timeout: 300_000 });
      await sleep(500);
    },
  },
  {
    name: "command-palette",
    async setup(a, page) {
      await a.view("Treemap");
      await page.keyboard.press("Control+K");
      await page.getByRole("dialog").waitFor();
      await sleep(300);
    },
    async teardown(_a, page) {
      await page.keyboard.press("Escape");
      await sleep(200);
    },
  },
  {
    name: "grew-most",
    // Compares with the baseline scan demofs saved three weeks before
    // (only when this script generated the demo folder).
    async setup(a, page) {
      await page.getByRole("button", { name: "Scans" }).click();
      const compare = page.getByRole("menuitem", { name: /^Compare with previous scan/ });
      await compare.waitFor();
      await sleep(500); // the baselines are listed asynchronously
      if (await compare.isDisabled()) {
        await page.keyboard.press("Escape");
        return false;
      }
      await compare.click();
      for (let i = 0; i < 60; i++) {
        try {
          await a.view("Grew most");
          await a.select(opts.demo);
          return true;
        } catch {
          await page.keyboard.press("Escape");
          await sleep(500);
        }
      }
      throw new Error("the Grew most view did not appear");
    },
    async teardown(_a, page) {
      await page.getByRole("button", { name: "Scans" }).click();
      await page.getByRole("menuitem", { name: "Stop comparing" }).click();
      await sleep(200);
    },
  },
];

async function shoot(url, outDir) {
  mkdirSync(outDir, { recursive: true });
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({
      viewport: VIEWPORT,
      deviceScaleFactor: SCALE,
      colorScheme: "light",
      reducedMotion: "reduce",
      userAgent: USER_AGENT,
      locale: "en-US",
      timezoneId: "UTC",
    });
    const page = await context.newPage();
    // The page's clock stands still where the server's does (relative
    // dates); timers still run.
    await page.clock.setFixedTime(new Date(DEMO_NOW));
    const problems = [];
    page.on("pageerror", (e) => problems.push(e.message));
    // ?titlebar=custom: the app draws its own title bar with the window
    // buttons, as on Windows (window.go), which frames the shot as a window.
    await page.goto(`${url}/?titlebar=custom`);
    await page.addStyleTag({ content: STILL_CSS });
    await page.getByText(/^Scanned [\d,]+ files/).waitFor({ timeout: 120_000 });
    await page.evaluate(() => document.fonts.ready);
    const a = app(page);
    const only = opts.only?.split(",");
    for (const shot of SHOTS) {
      if (only && !only.includes(shot.name)) {
        continue;
      }
      log(shot.name);
      if ((await shot.setup(a, page)) === false) {
        log(`${shot.name}: skipped (no baseline scan to compare with)`);
        continue;
      }
      await a.rest();
      await steadyDurations(page);
      for (const scheme of ["light", "dark"]) {
        await page.emulateMedia({ colorScheme: scheme });
        await sleep(350);
        const png = await page.screenshot({ type: "png" });
        await frame(png, join(outDir, `${shot.name}-${scheme}.png`), scheme === "dark");
      }
      await page.emulateMedia({ colorScheme: "light" });
      await shot.teardown?.(a, page);
    }
    if (problems.length) {
      throw new Error("the page reported errors:\n" + problems.join("\n"));
    }
  } finally {
    await browser.close();
  }
}

async function main() {
  const outDir = resolve(opts.out);
  if (opts.url) {
    await shoot(opts.url.replace(/\/$/, ""), outDir);
    return;
  }
  const work = mkdtempSync(join(tmpdir(), "moraina-shots-"));
  let server;
  try {
    const demo = resolve(opts.demo);
    const configDir = join(work, "config");
    mkdirSync(configDir);
    // No autosave: the server's own scan would be the folder's newest saved
    // scan, and "Compare with previous scan" would pick it over the baseline.
    writeFileSync(join(configDir, "settings.json"), JSON.stringify({ snapshots: { autosave: false } }));
    if (isEmptyDir(demo)) {
      // The baseline goes to the config folder's autosaves, sealed with its
      // key (MORAINA_CONFIG_DIR), so that the app offers it as the folder's
      // previous scan.
      log("generating the demo folder:", demo);
      const baseline = join(configDir, "scans", "demo-baseline.moraina");
      execFileSync("go", ["run", "./tools/demofs", "-now", DEMO_DAY, "-baseline", baseline, demo], {
        cwd: repo,
        stdio: "inherit",
        env: { ...process.env, MORAINA_CONFIG_DIR: configDir },
      });
    } else {
      log("the demo folder exists: no baseline scan, the grew-most shot is skipped");
    }
    const exe = opts.app ? resolve(opts.app) : buildServer(work);
    server = await startServer(exe, demo, opts.port, configDir);
    log("server at", server.url);
    await shoot(server.url, outDir);
    log("wrote", outDir);
  } finally {
    if (server && server.proc.exitCode === null) {
      // Wait for it to quit: Windows keeps its files (the log, the
      // executable) locked until then.
      const exited = new Promise((r) => server.proc.once("exit", r));
      server.proc.kill();
      await Promise.race([exited, sleep(10_000)]);
    }
    rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 });
  }
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
