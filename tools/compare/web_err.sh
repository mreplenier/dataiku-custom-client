S=$(dirname "$0"); OUT=$1; shift
. "$S/env.sh"
timeout 90 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=SINISTRES&object=compute_contrats_enrichis&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 '[...document.querySelectorAll("button")].find(b=>b.textContent.trim()=="Éditer le code").click(); 1' \
 'new Promise(r=>setTimeout(r,800)).then(()=>{const c=document.getElementById("editor-code"); c.value=c.value.replace("    SELECT\n","    SELECT JION\n"); c.dispatchEvent(new Event("input",{bubbles:true})); document.getElementById("editor-run").click(); return 1})' \
 'new Promise(r=>setTimeout(r,2500)).then(()=>1)' "$@"
