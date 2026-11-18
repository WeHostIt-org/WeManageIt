#!/bin/sh
# Starts each demo page under Xvfb, takes a screenshot and checks the app
# exits cleanly: ci/smoke-x11.sh path/to/wemanageit-desktop out-dir
set -eu
bin="$1"
out="${2:-smoke}"
mkdir -p "$out"
"$bin" --version
for page in connect password wait shell terminal executions stepup server images stack compose infra updates inbox alerts about search appearance light; do
  SLINT_BACKEND=winit-software xvfb-run -a -s "-screen 0 1400x860x24" \
    "$bin" --demo "$page" --exit-after 4 --screenshot "$out/$page.png"
  test -s "$out/$page.png"
done
echo "smoke ok"
