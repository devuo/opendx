'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const { workspaceName, profiles, openProfiles } = require('./profiles.cjs');

const workspace = 'https://qa-offline.slack.com/';
async function temporaryHome(t) {
  const home = await fs.mkdtemp(path.join(os.tmpdir(), 'opendx-profile-test-'));
  t.after(() => fs.rm(home, { recursive: true, force: true, maxRetries: 5 }));
  return home;
}

test('accepts only canonical HTTPS workspace roots', () => {
  for (const name of ['a', 'opendx-qa', 'opendx123', 'a'.repeat(63), 'qa-offline.enterprise']) {
    assert.equal(workspaceName('https://' + name + '.slack.com/'), name);
  }
  for (const invalid of [
    undefined, null, '', 'https://slack.com/', 'https://a.b.slack.com/', 'https://a.enterprise.enterprise.slack.com/', 'https://x.slack.com.evil.invalid/',
    'https://example.invalid@qa.slack.com/', 'https://qa.slack.com@example.invalid/', 'http://qa.slack.com/',
    'https://qa.slack.com:443/', 'https://qa.slack.com', 'https://qa.slack.com./', 'https://qa.slack.com//',
    'https://qa.slack.com/abc/..', 'https://qa.slack.com/%2e', 'https://qa.slack.com/path', 'https://qa.slack.com/?',
    'https://qa.slack.com/#', 'https://qa.slack.com/?code=redacted', 'https://qa.slack.com/\n',
    ' https://qa.slack.com/', 'https://qa-.slack.com/', 'https://-qa.slack.com/', 'https://q_a.slack.com/',
    'https://qä.slack.com/', 'https://%71a.slack.com/', 'https://' + 'a'.repeat(64) + '.slack.com/',
  ]) assert.throws(() => workspaceName(invalid));
});

test('same workspace reuses its private directories, another gets a distinct set', async (t) => {
  const home = await temporaryHome(t);
  const dirs = await profiles(home, workspace);
  const root = path.join(home, 'Library', 'Application Support', 'opendx', 'Slack QA', 'qa-offline');
  assert.deepEqual(dirs, ['OPENDX1', 'OPENDX2', 'OPENDX3'].map((name) => path.join(root, name)));
  assert.deepEqual(await profiles(home, workspace), dirs);
  assert.equal(new Set([...dirs, ...await profiles(home, 'https://other.slack.com/')]).size, 6);
  assert.equal(new Set([...dirs, ...await profiles(home, 'https://qa-offline.enterprise.slack.com/')]).size, 6);
  for (const dir of dirs) assert.equal((await fs.stat(dir)).mode & 0o077, 0);
});

test('rejects symlinks and unrelated pre-existing profiles', async (t) => {
  const home = await temporaryHome(t);
  const dir = path.join(home, 'Library', 'Application Support', 'opendx', 'Slack QA', 'qa-offline');
  await fs.mkdir(dir, { recursive: true, mode: 0o700 });
  await fs.symlink(home, path.join(dir, 'OPENDX1'));
  await assert.rejects(profiles(home, workspace));
  await fs.unlink(path.join(dir, 'OPENDX1'));
  await fs.mkdir(path.join(dir, 'OPENDX1'), { mode: 0o700 });
  await assert.rejects(profiles(home, workspace));
});

// Optional Chromium smoke. Use fresh temporary profiles, block DNS, stay offline
// and fulfil all requests in memory, including the initial workspace page.
test('offline Chromium opens three cards and three simulated Slack tabs', {
  skip: process.argv.indexOf('--smoke') === -1,
}, async (t) => {
  const home = await temporaryHome(t);
  const { chromium } = require('@playwright/test');
  const contexts = [];
  const browser = {
    async launchPersistentContext(dir, options) {
      const context = await chromium.launchPersistentContext(dir, {
        ...options, chromiumSandbox: false, headless: true, offline: true,
        executablePath: process.platform === 'linux' && require('node:fs').existsSync('/usr/bin/chromium')
          ? '/usr/bin/chromium' : undefined,
        args: [...options.args, '--host-resolver-rules=MAP * ~NOTFOUND'],
      });
      contexts.push(context);
      await context.route('**/*', (route) => route.fulfill({ contentType: 'text/html', body: '<title>Offline</title>' }));
      return context;
    },
  };
  const session = await openProfiles(browser, home, workspace);
  try {
    assert.equal(contexts.length, 3);
    for (const [index, context] of contexts.entries()) {
      const pages = context.pages();
      assert.equal(await pages.at(-2).title(), 'OPENDX' + (index + 1) + ' · qa-offline · opendx QA');
      assert.equal(pages.at(-1).url(), workspace);
      assert.equal(await pages.at(-1).title(), 'Offline');
      await pages.at(-1).evaluate((i) => localStorage.setItem('test-profile', String(i)), index);
    }
    await Promise.all(contexts.flatMap((context) => context.pages()).map((page) => page.close()));
    await session.closed;
  } finally {
    await session.close();
    await session.closed;
  }

  contexts.length = 0;
  const reopened = await openProfiles(browser, home, workspace);
  try {
    for (const [index, context] of contexts.entries()) {
      assert.equal(await context.pages().at(-1).evaluate(() => localStorage.getItem('test-profile')), String(index));
    }
  } finally {
    await reopened.close();
    await reopened.closed;
  }
});

test('Finder can use the default NVM installation without a login shell', async (t) => {
  const home = await temporaryHome(t);
  const nvm = path.join(home, '.nvm');
  await fs.mkdir(nvm);
  await fs.writeFile(path.join(nvm, 'nvm.sh'), `
    nvm() {
      [[ "$*" == "use --silent default" ]] || return 1
      export PATH="$NVM_DIR/bin:$PATH"
    }
  `);
  await fs.mkdir(path.join(nvm, 'bin'));
  await fs.symlink(process.execPath, path.join(nvm, 'bin/node'));
  await fs.symlink(process.execPath, path.join(nvm, 'bin/npm'));
  const { execFileSync } = require('node:child_process');
  const output = execFileSync('/bin/bash', ['-eu', '-c',
    'source ./node.sh; command -v node; command -v npm'], {
    cwd: __dirname, env: { HOME: home, PATH: '/no-node' }, encoding: 'utf8',
  });
  assert.equal(output, nvm + '/bin/node\n' + nvm + '/bin/npm\n');
});
