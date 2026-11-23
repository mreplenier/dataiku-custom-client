# web_hist.sh OUT.png [JS ...]: the editor of compute_contrats_enrichis on its
# Historique view, then each JS.
S=$(dirname "$0"); OUT=$1; shift
. "$S/env.sh"
timeout 90 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=SINISTRES&object=${OBJ:-compute_contrats_enrichis}&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 '[...document.querySelectorAll("button")].find(b=>b.textContent.trim()=="Éditer le code").click(); 1' \
 'new Promise(r=>setTimeout(r,800)).then(()=>{document.getElementById("editor-mode-history").click(); return 1})' \
 'new Promise(r=>setTimeout(r,2500)).then(()=>1)' "$@"
