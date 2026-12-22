#!/data/data/com.termux/files/usr/bin/bash
cd "$HOME/apps/job-radar" || exit 1
set -a && source .env && set +a

flock -n /tmp/job-radar.lock ./job-radar 2>&1 | tee -a radar.log
