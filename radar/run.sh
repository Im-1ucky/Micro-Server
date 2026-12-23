#!/data/data/com.termux/files/usr/bin/bash
cd "$HOME/apps/radar" || exit 1
set -a && source .env && set +a

MODE="${1:-india}"
if [ "$MODE" = "foreign" ]; then
  export INCLUDE_FOREIGN=true
else
  export INCLUDE_FOREIGN=false
fi

flock -n $TMPDIR/radar.lock ./radar 2>&1 | tee -a radar.log
