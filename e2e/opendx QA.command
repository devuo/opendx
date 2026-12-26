#!/bin/bash
# Finder entry point for local, interactive QA. No Slack credentials required.
set -eu
cd "$(dirname "$0")"
export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$PATH"
unset SLACK_BOT_TOKEN OPENDX_SLACK_CLIENT_SECRET OPENDX_SESSION_SECRET DEBUG PWDEBUG
alert() {
  /usr/bin/osascript -e 'on run argv' -e 'display alert "opendx QA" message (item 1 of argv)' -e 'end run' "$1"
}
source ./qa/node.sh
if ! node_ready; then
  alert 'Node.js 20+ and npm are required. Install them and reopen this launcher.'
  exit 1
fi
choice=$(/usr/bin/osascript -e 'button returned of (display dialog "Open three separate Slack profiles for manual sign-in, or rehearse a Snapshot using simulated Slack. Neither option sends messages." with title "opendx QA" buttons {"Cancel", "Offline test", "Slack profiles"} default button "Slack profiles" cancel button "Cancel")') || exit 0
if [[ "$choice" == "Slack profiles" ]]; then
  workspace=$(/usr/bin/osascript -e 'text returned of (display dialog "Enter the test workspace home URL. Never paste a sign-in link or a token." with title "opendx QA" default answer "https://" buttons {"Cancel","Open"} default button "Open" cancel button "Cancel")') || exit 0
fi
if [[ ! -x node_modules/.bin/playwright ]] || ! node -e '
  const locked = require("./package-lock.json").packages["node_modules/@playwright/test"].version;
  const installed = require("@playwright/test/package.json").version;
  const browser = require("@playwright/test").chromium.executablePath();
  process.exit(locked === installed && require("node:fs").existsSync(browser) ? 0 : 1);
' 2>/dev/null; then
  /usr/bin/osascript -e 'display dialog "Install the locked Playwright dependencies and download Chromium on this Mac?" with title "opendx QA" buttons {"Cancel","Install"} default button "Install" cancel button "Cancel"' >/dev/null || exit 0
  npm ci --no-fund --no-audit --ignore-scripts && node_modules/.bin/playwright install chromium || { alert 'Playwright installation failed.'; exit 1; }
fi
if [[ "$choice" == "Slack profiles" ]]; then
  node qa/profiles.cjs "$workspace" || { alert 'Could not open the three profiles. Check the workspace URL and close any existing opendx QA browsers.'; exit 1; }
else
  cd ..
  if go test -tags slackqa ./internal/app -run '^(TestQAPickerBoundary|TestHybridSandboxLocal)$' -count=1 -timeout=5m -args -hybrid-browser; then
    alert 'Offline test passed for three simulated identities.'
  else
    alert 'Offline test failed. Check the Go toolchain and the local test output.'
    exit 1
  fi
fi
