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
// exist or is empty.

import { spawn, execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, statSync } from "node:fs";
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
    .png({ palette: true, quality: 90, effort: 10, compressionLevel: 9 })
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
      await a.select("/home/demo");
    },
  },
  {
    name: "largest-files",
    async setup(a) {
      await a.select("/home/demo");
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
      await page.getByRole("button", { name: "Stop", exact: true }).waitFor({ state: "detached", timeout: 300_000 });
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
      await shot.setup(a, page);
      await a.rest();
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
    if (isEmptyDir(demo)) {
      log("generating the demo folder:", demo);
      execFileSync("go", ["run", "./tools/demofs", demo], { cwd: repo, stdio: "inherit" });
    }
    const exe = opts.app ? resolve(opts.app) : buildServer(work);
    const configDir = join(work, "config");
    mkdirSync(configDir);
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
