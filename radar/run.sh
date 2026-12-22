#!/data/data/com.termux/files/usr/bin/bash
cd "$HOME/apps/radar" || exit 1
set -a && source .env && set +a

flock -n /tmp/radar.lock ./radar 2>&1 | tee -a radar.log
