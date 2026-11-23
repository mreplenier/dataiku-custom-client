#!/bin/sh
# fresh.sh: restarts the demo (Go server on 7799) and dku serve (7800) on a
# fresh synthetic DSS, and writes the config native.sh uses. SF=1 adds the
# demo's synthetic Snowflake; DEMO_FLAGS goes to the demo (-latency 1500ms
# to catch loading states).
. "$(dirname "$0")/env.sh"
pkill -x demo; pkill -x dku; sleep 0.5
cd "$W"
./demo -port 7799 ${SF:+-snowflake} $DEMO_FLAGS > demo.log 2>&1 &
sleep 1.5
DEV=$(grep "^DSS dev=" demo.log | sed -E 's/DSS dev=([^ ]+) prod=([^ ]+)/\1/')
PROD=$(grep "^DSS dev=" demo.log | sed -E 's/DSS dev=([^ ]+) prod=([^ ]+)/\2/')
mkdir -p rscfg
if [ -n "$SF" ]; then
  ACCOUNT=$(grep '^SNOWFLAKE ' demo.log | cut -d' ' -f2)
  SNOW=',"snowflake":{"account":"'$ACCOUNT'","warehouse":"DEMO_WH","role":"ANALYST","connections":["snowflake_prod"],"token":"demo-pat"}'
fi
printf '{"defaultInstance":"dev","instances":[{"name":"dev","url":"%s","role":"design"},{"name":"prod","url":"%s","role":"automation"}]%s}\n' "$DEV" "$PROD" "$SNOW" > rscfg/config.json
rm -f rscfg/ui.json
DKU_CONFIG_DIR="$W/rscfg" DKU_DEV_API_KEY=demo DKU_PROD_API_KEY=demo HOME="$W" "$R/target/debug/dku" serve -port 7800 > rs.log 2>&1 &
sleep 1
