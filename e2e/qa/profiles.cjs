// macOS, from e2e: node qa/profiles.cjs https://your-workspace.slack.com/
// Login is manual in each window. Chromium retains its own local profile.
// No sign-in automation, session export, screenshots, traces or recordings.
'use strict';

const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const { once } = require('node:events');

const accounts = ['OPENDX1', 'OPENDX2', 'OPENDX3'];
const colors = ['#155e75', '#6b21a8', '#9a3412'];

function workspaceName(input) {
  // Validate the literal input before any URL normalization (including dot segments).
  const match = typeof input === 'string' &&
    /^https:\/\/([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.enterprise)?)\.slack\.com\/$/.exec(input);
  if (!match || new URL(input).href !== input) throw new Error('Invalid Slack workspace URL');
  return match[1];
}

async function ensureDirectory(dir, privateOnly) {
  let created = true;
  try {
    await fs.mkdir(dir, { mode: 0o700 });
  } catch (error) {
    if (error.code !== 'EEXIST') throw error;
    created = false;
  }
  const stat = await fs.lstat(dir);
  if (!stat.isDirectory() || stat.uid !== process.getuid() || (privateOnly && (stat.mode & 0o077))) {
    throw new Error('Unsafe profile directory');
  }
  return created;
}

async function profiles(home, url) {
  const workspace = workspaceName(url);
  let dir = home;
  for (const part of ['Library', 'Application Support', 'opendx', 'Slack QA', workspace]) {
    dir = path.join(dir, part);
    await ensureDirectory(dir, part === 'Slack QA' || part === workspace);
  }
  const dirs = [];
  for (const account of accounts) {
    const profile = path.join(dir, account);
    const marker = path.join(profile, '.opendx-slack-qa');
    const label = workspace + '/' + account;
    if (await ensureDirectory(profile, true)) {
      await fs.writeFile(marker, label, { flag: 'wx', mode: 0o600 });
    } else {
      const stat = await fs.lstat(marker);
      if (!stat.isFile() || stat.uid !== process.getuid() || stat.size !== label.length ||
          await fs.readFile(marker, 'utf8') !== label) throw new Error('Unmanaged profile');
    }
    dirs.push(profile);
  }
  return dirs;
}

function identityCard(workspace, i) {
  return `<!doctype html><html lang="en"><head><meta charset="utf-8">
  <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
  <title>${accounts[i]} · ${workspace} · opendx QA</title>
  <style>body{background:#f8fafc;color:#172033;font:1.15rem/1.5 system-ui;margin:9vh auto;padding:2rem;max-width:38rem}
  main{background:white;border-top:10px solid ${colors[i]};padding:2rem;border-radius:1rem}
  h1{font-size:clamp(3rem,10vw,6rem);color:${colors[i]};line-height:1;margin:.25em 0}strong{overflow-wrap:anywhere}</style></head>
  <body><main>opendx · Slack QA · Profile ${i+1} of 3<h1>${accounts[i]}</h1>
  <strong>${workspace}.slack.com</strong>
  <p>Sign in to the Slack tab with the account shown above.</p>
  <p>Check the account and workspace before continuing. This profile retains the session on this Mac.</p>
  </main></body></html>`;
}

async function openProfiles(browser, home, url) {
  const workspace = workspaceName(url);
  const dirs = await profiles(home, url);
  const contexts = [];
  const closed = [];
  const close = () => Promise.allSettled(contexts.map((context) => context.close()));
  try {
    for (const [i, dir] of dirs.entries()) {
      const context = await browser.launchPersistentContext(dir, {
        headless: false, viewport: null, acceptDownloads: false, chromiumSandbox: true,
        // Keep macOS keychain protections enabled for persistent profiles.
        ignoreDefaultArgs: ['--password-store=basic', '--use-mock-keychain'],
        args: ['--disable-sync', '--window-size=980,760', '--window-position=' + (30 + i * 60) + ',' + (35 + i * 50)],
      });
      contexts.push(context);
      closed.push(once(context.browser(), 'disconnected'));
      // Reuse only the untouched blank tab supplied by Chromium. On macOS
      // closing every window may leave a browser process alive.
      const watch = (page) => page.once('close', () => {
        if (context.pages().length === 0) void context.close().catch(() => {});
      });
      context.on('page', watch);
      for (const page of context.pages()) watch(page);
      const card = context.pages().find((page) => page.url() === 'about:blank') ?? await context.newPage();
      await card.setContent(identityCard(workspace, i));
      const slack = await context.newPage();
      await slack.goto(url, { waitUntil: 'commit', timeout: 45_000 });
      await slack.bringToFront();
    }
    return { close, closed: Promise.all(closed) };
  } catch (error) {
    await close();
    throw error;
  }
}

async function main() {
  if (process.platform !== 'darwin' || process.argv.length !== 3) throw new Error();
  const url = process.argv[2];
  workspaceName(url);
  delete process.env.DEBUG;
  delete process.env.PWDEBUG;
  const { chromium } = require('@playwright/test');
  const session = await openProfiles(chromium, os.homedir(), url);
  process.once('SIGINT', session.close);
  process.once('SIGTERM', session.close);
  console.log('Sign in to OPENDX1, OPENDX2 and OPENDX3 in their separate windows. Close the windows to finish.');
  await session.closed;
  process.removeListener('SIGINT', session.close);
  process.removeListener('SIGTERM', session.close);
}

if (require.main === module) {
  main().catch(() => {
    console.error('Could not open profiles. Use the workspace root URL with a trailing slash and check that all profile directories are private and available.');
    process.exitCode = 1;
  });
}

module.exports = { workspaceName, profiles, openProfiles };
