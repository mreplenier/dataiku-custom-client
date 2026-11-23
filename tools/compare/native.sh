#!/bin/sh
# native.sh OUT.png CLICKS AFTER [VAR=value...]: the native window on
# SINISTRES/$OBJ (compute_contrats_enrichis by default) against the running
# demo, clicked at CLICKS and captured AFTER whole seconds.
. "$(dirname "$0")/env.sh"
OUT=$1; CLICKS=$2; AFTER=$3; shift 3
timeout 120 env DKU_CONFIG_DIR="$W/rscfg" DKU_DEV_API_KEY=demo DKU_PROD_API_KEY=demo HOME="$W" DKU_SNAPSHOT=$OUT DKU_SNAPSHOT_CLICKS="$CLICKS" DKU_SNAPSHOT_AFTER=$AFTER "$@" \
  "$R/target/debug/dku" native ${PROJ:-SINISTRES}/${OBJ:-compute_contrats_enrichis} > "$W/native.log" 2>&1
