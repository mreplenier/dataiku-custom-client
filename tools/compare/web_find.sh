# web_find.sh OUT.png [extra JS...]: the recipe editor of compute_contrats_enrichis, Ctrl+H, "cont".
S=$(dirname "$0"); OUT=$1; shift
. "$S/env.sh"
timeout 60 python3 $S/cdp.py "http://127.0.0.1:$RS_PORT/#project=SINISTRES&object=compute_contrats_enrichis&instance=dev" $OUT \
 'document.querySelector("#fit")?.click(); 1' \
 '[...document.querySelectorAll("button")].find(b=>b.textContent.trim()=="Éditer le code")?.click(); 1' \
 'new Promise(r=>setTimeout(r,1500)).then(()=>{const c=document.getElementById("editor-code"); c.focus(); c.setSelectionRange(0,0); c.dispatchEvent(new KeyboardEvent("keydown",{key:"h",code:"KeyH",ctrlKey:true,bubbles:true,cancelable:true})); return !!c})' \
 'const w=document.getElementById("editor-code").parentElement; const q=w.querySelector(".find-q"); q.value="cont"; q.dispatchEvent(new Event("input")); w.querySelector(".find-count").textContent' "$@"
