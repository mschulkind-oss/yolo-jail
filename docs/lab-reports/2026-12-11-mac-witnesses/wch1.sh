#!/bin/bash
# W-CH1 witness: headless Chromium under seatbelt-self (positive case).
set -u
cd "$(dirname "$0")"
export PLAYWRIGHT_BROWSERS_PATH="$PWD/.pw-browsers"
mkdir -p .pw-npm && cd .pw-npm
[ -f package.json ] || npm init -y >/dev/null 2>&1
npm install --no-audit --no-fund playwright@1 >/dev/null 2>&1 || { echo "npm install failed"; exit 2; }
npx playwright install chromium >/dev/null 2>&1 || { echo "browser download failed"; exit 3; }
CHROME=$(node -e 'console.log(require("playwright").chromium.executablePath())')
echo "chrome=$CHROME"
UD=$(mktemp -d "$PWD/ud.XXXX")
"$CHROME" --headless --no-sandbox --disable-gpu --user-data-dir="$UD" --dump-dom 'data:text/html,<p>W-CH1-OK</p>' 2>chrome.err
echo "chrome exit=$?"
grep -o 'W-CH1-OK' chrome.err >/dev/null && echo dom-in-stderr
grep -i -E 'MachPortRendezvous|Permission denied \(1100\)|SIGTRAP|Trace/BPT' chrome.err | head -5
echo "== node launch"
node -e '
const { chromium } = require("playwright");
(async () => { const b = await chromium.launch({ headless: true, args: ["--no-sandbox","--disable-gpu"] });
  const p = await b.newPage(); await p.setContent("<p>W-CH1-OK</p>"); console.log("page:", await p.textContent("p")); await b.close(); })()
  .catch(e => { console.log("launch failed:", e.message.split("\n").slice(0,4).join(" | ")); process.exit(1); });'
echo "node exit=$?"
