S=$(dirname "$0"); OUT=$1; shift
. "$S/env.sh"
timeout 90 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=${PROJ:-SINISTRES}&object=${OBJ:-contrats_enrichis}&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 '[...document.querySelectorAll("button")].find(b=>b.textContent.trim()=="Réglages et données").click(); 1' \
 'new Promise(r=>setTimeout(r,'"${WAIT:-2500}"')).then(()=>1)' "$@"
